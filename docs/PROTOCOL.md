# fndeck 通信协议、双驱动与通用运行时规范

> 文档状态：已同步当前生产实现（迁移 `000021`；含单入口 HTTP/HTTPS/WebSocket 边缘网关、纯 Docker `0 → N` 跨机多实例、零停机滚动更新、多通道 `yamux` 连接池、WebSocket 零拷贝、粘性一致性哈希、边缘自上报调度、全网 CC 联防与双链防火墙）  
> 目标：定义 Hub、纯边缘网关与 Agent 的加密隧道协议、`docker` 与 `k3s-knative` 两种底层驱动的行为契约，以及免构建热加载运行时规范。

---

## 1. Hub ↔ Agent 通信与流量隧道协议

### Linux 节点资源采集

复用心跳 `metrics` 数字字段，旧版 Agent 可不发送。`cpu_percent`、`mem_percent`、`disk_percent` 为百分比，`cpu_cores` 为逻辑核数。`mem_used`、`mem_total`、`disk_used`、`disk_total` 单位为字节；`load1`、`load5`、`load15` 是系统平均负载，不是百分比。`rx_bps`、`tx_bps`、`read_bps`、`write_bps` 单位为字节/秒。差分指标需要两次有效采样，缺失或不可用时不补零。

容器中的 Agent 必须核实可见范围。在 LXC 内运行 Docker 时，可逐个只读绑定 `/proc/stat:/host/proc/stat:ro`、`/proc/meminfo:/host/proc/meminfo:ro`、`/proc/loadavg:/host/proc/loadavg:ro`，优先采用外层服务器的统计。磁盘使用率按 `df` 口径，以已用量除以已用量与普通用户可用量之和，容量总数包含保留块。CPU、内存和负载来自 Linux 的 `/proc` 视图，在虚拟化环境中可能与物理机不同。磁盘统计单个文件系统，不对整个服务器的卷做求和。可只读绑定宿主根分区上的一个普通文件（例如 `-v /etc/os-release:/host/root-marker:ro`），设置 `FNDECK_DISK_PATH=/host/root-marker`；若找不到对应块设备，磁盘吞吐不显示。

如果 LXCFS 根据读取进程的控制组返回数据，单文件挂载仍可能只显示代理容器自身的用量。对比 `free -m` 后如有此偏差，将 `server/manifest/deploy/fndeck-host-snapshot.service` 安装到外层服务器 `/etc/systemd/system/`，执行 `systemctl daemon-reload && systemctl enable --now fndeck-host-snapshot.service`，改用 `-v /run/fndeck-host-snapshot:/host/proc:ro` 替代上述三个单文件挂载。该服务每 2 秒原子更新统计，需保持运行并在停用时同步移除挂载。

已使用宿主网络的 Agent 可设 `FNDECK_NET_DEV_PATH=/proc/net/dev`；桥接网络可单独只读挂载 `/proc/1/net/dev:/host/proc/net/dev:ro` 并将该变量设为容器内路径。用 `FNDECK_NET_INTERFACES=eth0` 指定实际出口，多网卡用逗号分隔。无需特权模式，勿将整个宿主根目录或 `/proc` 挂进容器。以上设置只适用于管理员部署的节点代理，不向业务应用开放。

### 1.1 连接模型：单 Hub 控制面 + 多通道并行边缘数据隧道
为了解决 NAS 及边缘纯 Docker 设备处于家庭/内网、无公网 IP 的问题，**所有 Agent 统一采用主动出站长连接回连**，且**仅需配置 1 个 Hub 地址**：

- **控制面通道（Agent ↔ Hub）**：`WSS`（WebSocket over TLS）接入 `/agent/connect`，握手头携带 `X-Agent-ID`、`X-Agent-Token` 及能力协商头 `X-Tunnel-Capabilities: gzip`，封装 `yamux`（`KeepAliveInterval=30s`）承载控制流（默认每 `20s` 差量心跳，未变化的 `AppInstances`/`HostIPs` 自动省略、每 5 分钟全量兜底；载荷超过 `1KB` 自动走 `0x03` 定长 gzip 压缩帧，压缩率 `80%~90%`）。
- **多通道按需懒扩数据隧道池（Agent ↔ 边缘网关）**：Agent 收到 Hub 下发的 `sync_gateways` 清单后，对每台分配的边缘网关默认仅保活 `FNDECK_AGENT_TUNNEL_MIN_LANES=1` 条主通道（节省 75% 空闲保活包），本地每 `5s` 零流量监测活跃流数：单通道活跃流 `>= 32` 时自动按需拉起第 `2~N` 条独立 `WSS + yamux` 通道（上限 `FNDECK_AGENT_TUNNEL_LANES`，默认 `4`、最高 `16`）；总活跃流 `<= 4` 持续 `5 分钟` 后自动回收多余通道。全部业务流量（HTTP / HTTPS / WebSocket）统一经单入口网关穿透回源，不额外暴露四层公网端口。

### 1.2 心跳、省流治理与断线自愈
- **差量心跳与周期省流**：Agent 与边缘网关默认每 `20s`（可通过 `FNDECK_HEARTBEAT_INTERVAL_SEC` 调整，`5~60s`）发送精简差量心跳，并上报本端控制面累计收发字节数（`control_tx_bytes` / `control_rx_bytes`，同时暴露于 `/health` 的 `control_traffic`）；Hub 侧分布式归属键 TTL 为 `75s`。
- **快照内容哈希判重与按需 gzip**：Hub 对每台边缘网关记录上次已下发 `EdgeSnapshot` 的内容 `SHA-256`（忽略递增 `Version`）；`120s` 兜底巡检若哈希未变则直接跳过（**0 字节发送**），真有变更时走定长 `0x03` gzip 压缩帧推送；边缘网关访问日志 `10s` 攒批（满 250 条立即唤醒）、用量与分钟统计 `20s` 预聚合上报且空闲 0 流量。
- **指数退避重连**：Agent 断线后按 `1s → 2s → 4s → ... → 最大 30s` 自动重连；重连后同步本地实际运行状态与 Hub 期望状态做一次差量对账（Reconcile）。

### 1.3 K3s 节点的流量转发优化（可选直连旁路）
- 默认情况下，K3s Agent 同样支持经隧道代理流量（部署零网络配置，内网 K3s 也能直接公网暴露）。
- 如果 K3s 集群本身具有稳定的公网或同机房内网入口（Kourier Ingress 地址），节点配置允许标记 `direct_ingress_url`，Hub 网关可优先走直连反向代理以减少一跳中转延迟，隧道仅保留控制与日志流。

---

## 2. 统一驱动接口契约（Driver Interface）

无论底层是纯 Docker 还是 K3s + Knative，Agent 对 Hub 暴露的指令集完全一致：

| 指令 | 语义说明 |
| :--- | :--- |
| `ApplyRelease` | 下发或更新某个应用的期望版本（含运行轨道、代码包地址或镜像、环境变量、资源上限、扩缩容策略） |
| `DeleteApp` | 彻底停止并清理该应用的容器/Knative Service 及临时缓存 |
| `ScalePolicy` | 更新最小/最大副本数、单实例并发阈值或休眠超时（`docker` 与 `k3s-knative` 双驱动均已支持 `0 → N` 自动弹缩，上限 `1~20`） |
| `ProxyRequest` | 承接 Hub 隧道转发来的业务 HTTP/WebSocket 请求（触发冷启动唤醒后转发） |
| `StreamLogs` | 按行数或实时流式返回该应用的标准输出/错误日志与装包日志 |
| `InspectStatus` | 返回应用当前状态（`sleeping` / `starting` / `running` / `error`）、活跃实例数与最近错误 |
| `data.container_up` | 算力节点托管数据容器启动/原地无损重建（供 PG / Redis 托管池在线改参数与切换单机/哨兵/集群模式，严格保留持久化命名卷） |
| `data.container_remove` | 停止并清理算力节点上的托管 PG / Redis 数据容器及对应持久化数据卷 |
| `sync_gateways` | Hub 向算力节点 Agent 下发最新自动调度的边缘网关清单（Agent 仅配置 1 个 Hub 地址即可自动并行建连/摘除多台边缘网关的数据隧道） |
| `sync_ban_list` | Hub 向全网边缘网关与全部在线 Agent 广播全量或增量联防封禁/解封 IP 名单（Agent 在代理流入口校验 `ProxyHeader.client_ip` 实现二次联防拦截） |

### 1.4 Hub ↔ 纯边缘入口网关（`/gateway/connect`）协议与长连接零拷贝
- **连接认证与端点自上报**：独立边缘网关（`fndeck-gateway`）主动以 `WSS` 连向 Hub `/gateway/connect`，握手头携带 `X-Gateway-ID`、`X-Gateway-Token` 及编排/探测头（`X-Gateway-Public-URL`、`X-Gateway-Agent-WS-URL`、`X-Gateway-Peer-URL`、`X-Gateway-Listen-Port`、`X-Gateway-Host-IPs`），封装 `yamux` 控制会话，不直连主库与 Redis。
- **数据隧道地址生效优先级**：Hub 按「控制台手动覆盖（`edge_gateways.agent_ws_url`）> 网关编排显式上报（`FNDECK_AGENT_WS_URL` / `FNDECK_PUBLIC_URL`）> 网关网卡自动探测（公网 > 组网 > 局域网 + 端口）> Hub 观测源 IP」计算并同步全网 Agent。
- **高并发 WebSocket 零拷贝直通与连接限流分离**：
  - 边缘网关检测 `Upgrade: websocket` 后直接调用原生 `http.Hijacker.Hijack()` 接管底层 TCP，向目标 Agent 隧道写入原始升级请求并双向执行 32KB `sync.Pool` 零拷贝转发，彻底绕开 `httputil.ReverseProxy` 的缓冲与 GC 抖动；
  - 普通 HTTP 短请求按目标后端复用共享 `http.Transport` 连接池；
  - 短请求并发（`FNDECK_MAX_CONNS`，默认 `8192`）与 WebSocket 长连接并发（`FNDECK_MAX_LONG_CONNS`，默认 `50000`）拆分为独立配额互不挤占，单 IP 长连接上限自动放宽至 HTTP 上限的 8 倍。
- **应用级多后端负载均衡、实例级精准路由与同区亲和**：
  - 路由快照为每个应用下发全部健康节点后端 `Backends[]`（含 `node_uid`、`region`、`weight`、`active_conns`、`direct_ingress_url`、`draining`）；
  - 边缘网关 `BackendSelector` 支持 `least_conn`（最少活跃连接）、`round_robin`（平滑轮询）与 `consistent_hash`（Jump Consistent Hash 粘性路由）；
  - **实例级精准路由**：支持通过 `X-Fndeck-Instance` 请求头或 `?instance_id=` 查询参数精准定向到具体副本（`r0` 或 `<node_uid>/r0`，自动校验 `node_uid` 归属当前应用防跨应用越权）；在 `consistent_hash` 模式下网关同时将粘性键写入 `ProxyHeader.sticky_key` 透传至 Agent，由 Agent 在按序号稳定排序的本地多副本上执行 Jump Consistent Hash（设置 `min_scale == max_scale` 锁定固定副本即可彻底消除同机多副本房间脑裂），且对带实例/粘性键的 HTTP 请求自动隔离 Keep-Alive 连接池防止串容器；
  - **地域亲和调度（`region`）**：Hub 调度器（`ComputeAssignedGatewaysForNode`）优先为算力节点分配同 `region` 边缘网关并在无同区网关时平滑回退全局；边缘网关在 `least_conn` / `round_robin` 下优先转发到同 `region` 健康节点，而在 `consistent_hash` 下保持全局一致排序，避免跨区入口接入同一房间发生脑裂；
  - `sticky_key` 支持 `query:<param>`（如 `query:room_id`）、`header:<name>`（如 `header:X-Room-ID`）、`cookie:<name>` 与 `client_ip`。
- **下行指令（Hub → Gateway）**：`gw_sync_snapshot`（含多节点后端 `Backends`、路由策略/粘性键、静态清单、SNI 证书与安全策略）、`gw_sync_ban_list`、`gw_set_draining`。
- **上行指令（Gateway → Hub）**：`gw_heartbeat`（含 HTTP 并发与独立长连接数 `active_long_conns`、队列水位与编排端点）、`gw_report_bans`、`gw_report_logs`、`gw_report_usage`、`gw_fetch_static_asset`。

#### 关键环境变量一览（边缘网关与 Agent 调优）

| 组件 | 环境变量 | 默认值 | 说明 |
| :--- | :--- | :--- | :--- |
| Gateway | `FNDECK_PUBLIC_URL` | 空 | 推荐：公网入口地址，自动上报并推导 `agent_ws_url` 与 `peer_url` |
| Gateway | `FNDECK_MAX_CONNS` | `8192` | 单网关 HTTP 短请求全局并发上限 |
| Gateway | `FNDECK_MAX_LONG_CONNS` | `50000` | 单网关 WebSocket 长连接独立并发上限 |
| Gateway / Hub | `FNDECK_TRUSTED_PROXIES` | 内网默认段 | 可选：追加可信反向代理网段/IP（逗号分隔），亦可在控制台安全防护页热配置 |
| Gateway / Hub | `FNDECK_TRUST_CDN_HEADERS` | `false` | 可选：命中可信代理时优先识别标准 CDN 源 IP 头（`CF-Connecting-IP` / `True-Client-IP`） |
| Agent | `FNDECK_AGENT_TUNNEL_LANES` | `4` | 单网关最大并行 `yamux` 数据通道上限（按需懒扩，有效范围 `1~16`） |
| Agent | `FNDECK_AGENT_TUNNEL_MIN_LANES` | `1` | 单网关空闲最小保活通道数（默认 `1` 节省保活包，高并发长连接可预热设为 `4`） |
| Agent / Gateway | `FNDECK_HEARTBEAT_INTERVAL_SEC` | `20` | 差量心跳间隔秒数（范围 `5~60`，默认 `20s`） |
| Agent | `FNDECK_EGRESS_ALLOW_ENDPOINTS` | 空 | 可选：宿主机管理员级内网出站白名单（逗号分隔 `IP:Port` 或内网域名`:Port`，用于放行外部私有 Redis / PG 从库；严禁普通租户越权修改） |
| Hub | `FNDECK_LISTEN_ADDR` | `:8000` | 可选：覆盖 Hub HTTP 监听地址（`network_mode: host` 多副本部署时可直接设为 `:18001` 免冲突） |
| Hub | `FNDECK_ADVERTISE_PORT` | 自动推导 | 可选：bridge 映射端口模式下显式宣告宿主机外部端口，辅助自动探测多 IP 池 |
| Hub | `FNDECK_BOOTSTRAP_HUB` | 空 | 可选：新 Hub 副本极简入群引导地址（任意一台在线 Hub，支持逗号分隔多地址） |
| Hub | `FNDECK_HUB_JOIN_TOKEN` | 空 | 可选：10 分钟一次性 Hub 入群令牌（`fnh_` 前缀，用完即焚），配合 `FNDECK_BOOTSTRAP_HUB` 自动拉取共享 PG/Redis 与集群密钥并持久化到本地卷 |

### 1.5 全网多 IP 池自动上报、并发竞速择优与新 Hub 一次性入群协议

为了彻底消除多机、混合内网与虚拟组网环境下的手工 IP 编排复杂度，全网组件统一遵循 **“只需配置任意 1 个 Hub 地址 + 令牌 → 自动上报本机有效 IP 池 → Hub 汇总下发 → 客户端并发测速择优 + 断线自动切池”** 契约：

1. **统一有效 IP 池采集与过滤规范（`internal/netpool` + `hostmetrics.CollectHostIPs`）**：
   - 自动扫描宿主机处于 `UP` 状态的非回环网卡，过滤 Docker/CNI 虚拟网桥（`lo`、`docker*`、`br-*`、`veth*`、`cni*`、`flannel*`、`calico*`、`kube*`、`virbr*`、`podman*`、`tunl*`、`dummy*`、`vxlan*`）以及链路本地/多播地址，保留真实物理局域网 IPv4、虚拟组网 IPv4（如 `10.7.0.0/16` 等）及可选公网地址；
   - Hub 副本启动时自动汇总 `FNDECK_HUB_PEER_URL`（支持逗号分隔）与本机探测 IP + 监听端口（支持 `FNDECK_LISTEN_ADDR` / `FNDECK_ADVERTISE_PORT`），形成该 Hub 的候选通讯池 `peer_urls[]` 写入共享 Redis 存活表；
   - 边缘网关在握手与心跳中上报的 `host_ips` + `listen_port` + `advertised_*` 由 Hub 合并生成完整多路径隧道候选池 `AssignedGateway.agent_ws_urls[]` 下发给 Agent（同时保留 `agent_ws_url` 向后兼容旧版 Agent）。

2. **公共并发竞速择优与冷却故障转移（`internal/netpool.EndpointPool`）**：
   - **建连/重连竞速（Happy Eyeballs）**：对目标候选池中未处于冷却期的地址并发发起短超时 TCP 握手探测（默认 `2s`），**最先握手成功且延迟最低的地址立即胜出**并取消其余探测协程——同局域网自动走 `<1ms` 局域网直连、跨网自动命中虚拟组网地址、异网自动兜底公网入口；
   - **稳态保活不抖动**：长连接建立后保持当前胜出链路不动，避免在途流抖动；
   - **失败冷却与秒级切换**：当某地址建连失败或异常断开时标记短期冷却（默认 `15s`），若池内尚有其他未尝试候选地址，**300ms 内快速故障转移**切至下一个最快可达地址；仅当一整轮全部候选均不可达时进入 `1s → 30s` 指数退避；
   - **统一复用范围**：`Agent → Hub`、`Gateway → Hub`、`Agent → Gateway`（数据隧道池）、`Hub ↔ Hub`（跨副本控制转发）与新 Hub 启动引导均复用同一套 `internal/netpool`。

3. **新 Hub 副本一次性令牌自动入群与本地持久化（`internal/service/hubjoin`）**：
   - 超管在控制台通过 `POST /api/v1/admin/hubs/join-token` 签发 32 字节随机一次性令牌（`fnh_` 前缀，共享 Redis 仅存 SHA-256 哈希，默认 10 分钟 TTL）；
   - 新 Hub 仅需配置 `FNDECK_BOOTSTRAP_HUB`（任意在线 Hub 地址，支持逗号分隔）与 `FNDECK_HUB_JOIN_TOKEN`（推荐 `network_mode: host` + `FNDECK_LISTEN_ADDR` 实现零手配 IP）；
   - `fndeck-migrate` 与 `fndeck-hub` 在启动最早期调用 `hubjoin.EnsureBootstrappedFromEnv()`：
     1. 若环境变量已显式提供 `FNDECK_DB_DSN`（传统 `.env` 模式），直接跳过、100% 向后兼容；
     2. 否则若本地持久化引导文件（默认 `<FNDECK_ARTIFACT_DIR>/hub-cluster.env`，权限 `0600`）已存在，直接加载补齐环境变量（容器重启无需再次签发令牌）；
     3. 若尚无本地文件，先经 `netpool` 择优连接 `FNDECK_BOOTSTRAP_HUB` 调用 `POST /internal/cluster/join`（受前置防爆破守卫保护，服务端通过 Redis `GETDEL` 原子消费令牌用完即焚）获取集群引导包（含 PG / Redis 候选主机池、凭据与公共配置）；
     4. 新 Hub 用 `netpool` 对引导包中的 PG 与 Redis 候选地址池分别竞速选出**从本机出发最快可达的 PG 与 Redis 地址**拼装连接串，原子写入本地 `hub-cluster.env`（`0600`）并注入当前进程环境后继续正常迁移与启动。

---

## 3. 驱动 A：`docker` 驱动设计（NAS / 纯 Docker 主机）

面向纯 Docker 节点，目标是**极简、低内存占用、不丢首包**：

### 3.1 `0 → N` 单机/跨机自动弹缩与零停机滚动更新
1. **单机副本池与按需扩容**：纯 Docker 驱动支持与 K3s 一致的 `min_scale` / `max_scale`（`1~20`）/ `concurrency`（上限放开至 `50000`，适配万级轻量长连接）配置；每次请求支持按 `InstanceID` 定向、`StickyKey` 一致性哈希或默认最少活跃连接选择健康副本，若所有运行副本均达到 `concurrency` 阈值且未达本机上限，经 `singleflight` 自动拉起新容器副本（`fndeck-app-<id>-v<ver>-r<seq>`）；当 `min_scale == max_scale` 时锁定固定副本数，防止有状态房间服扩缩抖动。
2. **跨多台纯 Docker 服务器自动扩缩节点**：当应用所在纯 Docker 节点池存在多台在线主机且 `max_scale > 1` 时，Hub 后台巡检结合各节点心跳回报的 `active_conns` 与副本数评估负载水位：连续高压超过 `15s` 自动挑选同池空闲节点扩出新 `app_deployments` 并同步发版与更新边缘网关快照；连续低载超过 `5min` 先标记多余节点 `draining` 排空流量后再回收容器，杜绝抖动震荡。
3. **首包挂起与防并发雪崩**：`min_scale = 0` 时预建冷备容器壳，首包到达经 `singleflight` 合并唤醒并等待 `/__health` 就绪（最长 `15s`）。
4. **多实例零停机滚动更新与长连接优雅排空**：
   - **单机逐个滚动替换（`maxSurge = 1, maxUnavailable = 0`）**：每应用加串行发版锁防止并发踩踏；若当前已有旧副本在跑（哪怕 `min_scale = 0`），更新时按 `min(max_scale, max(min_scale, 当前在跑旧副本数))` 逐个拉起新副本并等待健康探针通过（新副本就绪前绝不覆写旧 `spec`），每就绪 1 个新副本即原子切入活跃池并立即配对下线 1 个旧副本——若该旧副本无活跃连接则先发 `/__drain` 后同步停机释放内存再滚下一个（防止单机内存翻倍 OOM），若仍有在途长连接则转后台按 `drain_grace_sec`（默认 `30s`，范围 `5~300s`）宽限排空；若第 1 个（金丝雀）新副本启动失败，自动销毁该失败容器并 100% 保留全部旧副本与旧版本状态继续对外服务。
   - **跨节点金丝雀逐批滚动**：当应用分布在多台算力节点时，Hub 先单独向第 1 台节点滚动并等待其新版本全部就绪，首节点失败立即短路中止且不触碰其余节点；首节点验证通过后再按小批次（`4` 台及以下严格逐台串行，`>4` 台每批 `2` 台）推进其余节点，并同步刷新边缘网关路由快照。
   - **同标签自定义镜像强制刷新**：`deploy_image` 发布新版本时自动下发 `pull_always = true`（非固定 `@sha256:` digest 的镜像会向仓库校验拉取最新清单，避免 `:latest` 等可变标签沿用旧本地镜像；拉取失败时旧容器纹丝不动）。
   - **日志聚合**：查询日志时自动汇总全部活跃副本并附带 `[node/instance]` 前缀。
5. **容器端口默认仅本地回环映射与单容器多端口路径分发**：租户容器主端口及自定义镜像声明的附加路径端口（`port_routes`，最多 `32` 条）均仅随机映射至宿主机 `127.0.0.1`（绝不向宿主机公网接口裸露），全部外部业务流量统一经 Agent 加密隧道由边缘网关单入口接入。路由优先级为：**前端静态页面命中优先 → 未命中时按 `port_routes` 最长路径前缀匹配 `ProxyHeader.target_port` 转发对应容器端口 → 其余流量走主端口**（`K3s-Knative` 节点受限于 Knative Serving 单端口规范仍沿用单端口）。
6. **空闲自动缩容**：空闲超过 `idle_timeout` 且活跃连接归零的多余副本自动停删回收，直至回到 `min_scale`。

### 3.2 容器安全与资源隔离参数
Agent 创建租户容器时强制写入：
- 资源限额：`NanoCPUs`、`Memory`、`MemorySwap`（禁止无限吃 swap）、`Ulimits` 显式放开 `nofile=65535`（防止万级 WSS/TCP 长连接撞上宿主机默认 `1024` 句柄上限）、按内存/CPU 档位自适应的 `PidsLimit`（`256`～`2048`，兼顾防 Fork 炸弹与高配多线程容器）。
- 文件系统与权限分级：
  - 代码热加载轨道（`code`）：强制 `ReadonlyRootfs = true`（根文件系统只读）、`CapDrop = ["ALL"]` 与非 root `10001:10001` 运行，仅挂载受限大小的 `/tmp`（`64MB, noexec, nosuid`）、只读代码包目录，以及 Node/Bun 依赖缓存只读双挂载（`/app/deps/node_modules:ro` 与 `/app/code/node_modules:ro`，确保 Node 原生 ESM `import` 与 CJS `require` 均可直接命中第三方依赖）。
  - 自定义 OCI 镜像轨道（`image`，受超管/镜像权限门禁保护）：开放容器自身可写根层（`ReadonlyRootfs = false`），在 `CapDrop = ["ALL"]` 基础上按需授予最小兼容能力集（`CHOWN` / `SETGID` / `SETUID` / `NET_BIND_SERVICE` / `DAC_OVERRIDE`）以兼容标准 Web/后端容器镜像，同时强制 `no-new-privileges:true`、禁止 `privileged` 与 `hostNetwork`、保持专用隔离网桥与双链防火墙、CPU/内存/PIDs/nofile 硬限制不弱化。
- 就绪探针与崩溃快速诊断：代码轨道探测 `/__health`（超时 `15s`），自定义镜像轨道支持 `/__health` 与 `/` 双探针兜底（超时 `30s`）；等待期间若容器异常退出或 OOMKilled，立即终止轮询并回传退出码与尾部容器日志。未带标签的镜像名自动补齐 `:latest` 防止拉取全仓库历史标签。
- **双链 `iptables` 宿主机与出站防护**：Agent 容器按最小权限授予 `cap_add: [NET_ADMIN]`（无需 `privileged`），镜像同时内置 `iptables`（nftables）与 `iptables-legacy` 并自动探测与宿主机 Docker 匹配的表后端；启动时幂等维护两条专用链：
  - `FNDECK-APP-EGRESS`（挂载至 `DOCKER-USER`，若宿主机无该链则自动兜底挂载至 `FORWARD`）：拦截租户容器访问私网网段（`10.0.0.0/8`、`172.16.0.0/12`、`192.168.0.0/16`、`100.64.0.0/10`）、链路本地与云元数据段（`169.254.0.0/16`），自动精确放行受控数据面与超管托管数据节点（含 PG 只读从库、托管 Redis），并支持节点管理员通过 `FNDECK_EGRESS_ALLOW_ENDPOINTS` 追加受控内网白名单；
  - `FNDECK-APP-INPUT`（挂载至 `INPUT`）：按租户子网拦截容器直接探测宿主机本机管理端口（如 SSH、数据库、宿主机面板、Agent/Hub 内网口），仅放行已建连接回包、DNS 与显式允许的本机代理端口。
- **依赖装包安全守卫**：解析 `package.json` / `requirements.txt` 时强制拦截本地文件路径、`git+`/`http(s)` 任意源与危险命令行参数，Node/Bun 装包默认附带 `--ignore-scripts` 阻断恶意安装钩子执行；装包失败时自动回传构建容器尾部 stderr 日志便于排障。

---

## 4. 驱动 B：`k3s-knative` 驱动设计（主力弹性扩容池）

面向 K3s 集群，Agent 以单 Pod 部署在集群独立命名空间（如 `fndeck-system`）中，通过 `client-go` 操控 **Knative Serving** 的自定义资源（CRD）。

### 4.1 工作负载映射
- 每个 `fndeck` 应用映射为一个独立命名空间或按 Workspace 隔离的命名空间内的 `serving.knative.dev/v1` `Service` 资源。
- **核心扩缩容注解自动映射**：
  - `autoscaling.knative.dev/min-scale`：默认 `0`（真缩容到零），可按需设为 `1` 防冷启动。
  - `autoscaling.knative.dev/max-scale`：受空间配额与节点池上限限制（如默认最大 `5`）。
  - `autoscaling.knative.dev/target`：单副本并发请求阈值（如 `20`），超出自动拉新副本。
  - `autoscaling.knative.dev/scale-to-zero-pod-retention-period`：空闲缩容等待窗口（默认 `5m`）。

### 4.2 零停机发布与一键回滚
- 每次调用 `deploy_code` 或 `deploy_image`，生成新的版本元数据并写入 `Knative Service` 注解 `fndeck.release-id`，触发 Knative 自动创建新 `Revision`；其中容器默认配置 `readinessProbe`（`code` 轨道探测 HTTP `/__health`，`image` 轨道探测 TCP `containerPort`），`deploy_image` 与 `:latest` 自定义镜像自动设置 `imagePullPolicy: Always`。
- Agent 下发后会轮询 `Knative Service` 的 `status.observedGeneration` 与 `Ready` 条件，确认新 Revision 真正通过就绪探针且完成切流后才回报成功；若新 Revision 崩溃或拉镜像失败立即报错返回，Knative 底层自动保持旧 Revision 承接 100% 流量零停机。调用 `rollback_app` 时切回历史版本，**秒级完成回滚**。

### 4.3 多租户安全隔离
- 每个 Workspace 对应独立的 Kubernetes `Namespace`，强制绑定 `ResourceQuota`（总 CPU/内存上限）、`LimitRange`（单 Pod 默认上限）和 `NetworkPolicy`（默认禁止跨命名空间互通、禁止访问集群内控制面与宿主机私网）。

---

## 5. 双轨通用运行时与依赖缓存机制

### 5.1 主流云函数标准兼容约定（零私有签名，方便开发与迁移）
`fndeck` 不强加私有函数接口规范，通用运行时在启动时自动识别并兼容以下行业已有云函数写法，开发者和 AI 可直接复用或无缝迁移既有函数代码：

- **Node / Bun / JS / TS 运行时（`fndeck/runtime-node`、`fndeck/runtime-bun`）**：
  1. **Web Fetch / 标准边缘函数风格**：`export default { async fetch(request, env, ctx) { return Response.json(...) }, websocket: { ... } }`（支持原生 WebSocket 升级与上下文注入）
  2. **Express / 请求响应中间件风格**：`export default async function (req, res) { res.status(200).json(...) }`（自动增强 `req.query`、`req.body`、`res.status().json()`、`res.send()`）
  3. **通用无服务器事件处理器风格**：`export const handler / main_handler / main = async (event, context) => ({ statusCode: 200, headers: {}, body: '...' })`
  - 预装高频依赖：`zod`、`axios` / 原生 `fetch`、`dayjs`、`uuid` 等。
- **Python 运行时（`fndeck/runtime-python`）**：
  1. **标准 ASGI（FastAPI / Starlette / Litestar）**：导出 `app` 对象，零改动挂载
  2. **标准 WSGI（Flask / Bottle / Django）**：导出 `app` 或 `application`，自动通过 `a2wsgi` 适配
  3. **通用无服务器事件处理器风格**：导出 `def handler(event, context)`、`def main_handler(event, context)` 或 `def main(request)`（自动封装标准 HTTP Proxy Event v2 字典，支持返回 `{statusCode, headers, body}` 或直接返回 `dict`）
  - 预装高频依赖：`fastapi`、`uvicorn`、`a2wsgi`、`flask`、`httpx`、`pydantic` 等。

### 5.2 代码分发与依赖哈希缓存流程
1. **代码包打包**：AI 通过 MCP/API 提交源码文件映射（JSON 或 tar.gz）后，Hub 计算内容 SHA-256 存入制品存储，生成内网可拉取的签名 URL。
2. **依赖清单分层缓存（解决慢启动痛点）**：
   - 若提交包含额外的 `package.json` 或 `requirements.txt`：
     - 计算规范化后的**依赖哈希 `deps_hash`**。
     - 节点/集群侧按 `runtime + deps_hash` 维护共享只读依赖缓存目录（Docker 节点挂本地命名卷，K3s 节点挂共享缓存 PVC 或预构建依赖层）。
     - **缓存命中**：容器启动直接挂载对应 `node_modules` / `site-packages`，**跳过装包，1～2 秒完成冷启动**。
     - **缓存未命中**：在发布阶段由受限的临时装包容器（限时如 `120s`、受内存限制）完成依赖安装并写入只读缓存，装包日志同步回传给 AI；安装成功后才切流上线，避免在线请求被漫长装包阻塞。
   - **重依赖降级引导**：若依赖包含 C/C++ 编译失败或需要系统级二进制（如 `ffmpeg`、`playwright`），错误信息明确提示 AI 改走“自定义镜像轨道”。

### 5.3 自动注入的运行时环境变量
容器启动时由驱动自动注入以下标准环境变量（应用无需硬编码配置）：
- `PORT=8080`（统一监听端口）
- `FNDECK_APP_ID` / `FNDECK_RELEASE_ID` / `FNDECK_WORKSPACE_ID`
- `FNDECK_NODE_UID` / `FNDECK_INSTANCE_ID`（所属算力节点 UID 与当前容器副本标识，如 `r0` 或 K8s Pod 名，供房间服注册、排空迁移与日志观测使用）
- `FNDECK_DATA_URL`（内置轻量数据 HTTP API 基地址）
- `FNDECK_DATA_TOKEN`（仅对该应用命名空间有效的受限数据令牌）
- `DATABASE_URL`（仅当应用显式开启进阶 PostgreSQL Schema 时注入）
- 用户/AI 通过 `set_env` 配置的自定义业务密钥
