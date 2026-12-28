# fndeck 实施路线图与验收标准

> 文档状态：M1~M11 已全部实现并完成真机/生产验收（当前数据库迁移版本 `000022`）  
> 目标：按“最小闭环 → K3s 弹性与数据层 → 多副本无状态扩容 → 控数分离纯边缘网关 → 纯 Docker 跨机多实例与单入口高并发长连接升级”的节奏推进，每阶段均有端到端可量化验收标准。

---

## 1. 阶段划分总览

| 阶段 | 状态 | 核心目标 | 交付物 |
| :--- | :--- | :--- | :--- |
| **M1：核心闭环（纯 Docker + 隧道 + MCP）** | 已验收 | 按 GoFrame v2 脚手架搭好 Hub 与 PG 主库迁移底座，在纯 Docker 主机跑通“AI 写码 → 隧道公网访问 → 0↔1 唤醒休眠 → 内置 KV 存数据” | GoFrame v2 Hub 基础版、PG 迁移脚本、Docker Agent、Node/Python 通用运行时、多用户/RBAC/PAT、REST API + CLI + MCP |
| **M2：K3s 真弹性 + 双轨 + 进阶 PG** | 已验收 | 接入 K3s + Knative Serving 实现 `0 → N` 并发自动扩缩容，补齐依赖缓存、自定义镜像轨道与自动 PG Schema | K3s Knative Agent、依赖哈希缓存器、自定义镜像部署、PG Schema 自动分配器、节点池一键迁移 |
| **M3：Vue 3 只读状态页 + 安全加固 + 部署清单** | 已验收 | 补齐 Vue 3 极简只读状态页、安全基线、主流云函数运行时兼容与容器编排清单 | Vue 3 前端状态页、标准云函数运行时兼容、Docker/K3s 部署清单与真实环境验证 |
| **M4（二期）：云关系数据库 HTTP SQL + Redis KV 驱动 + 单编排一键启停** | 已验收 | 接入可插拔 Redis KV（支持 Cluster 横向扩容与 PG 降级），补齐免驱动关系型 `/data/v1/sql` 与 `/data/v1/sql/batch`、已有应用补开 PG、MCP `query_app_sql` 及 `hub + postgres + redis` 一键单编排 | `KVStore` 双后端（Redis/PG）、HTTP SQL 事务代理与护栏、`PATCH /apps` 补开 PG、MCP `query_app_sql`、统一 Compose 分级编排 |
| **M5（第二阶段）：Hub 无状态多副本自动扩容 + S3 代码包 + 多 PG 实例池** | 已验收 | 消除 Hub 进程内单点，使网关、控制面与数据层全链路支持多副本自动扩容 | 公共 Redis 协调客户端、分布式 Agent 归属路由与跨副本转发、分布式 QPS 限流、S3/MinIO 代码包存储、多 PG 实例池/只读路由、K3s Hub HPA 清单 |
| **M6（管理控制台与可观测性治理，v0.4.x）** | 已验收 | 上线全屏 Vue 3 管理 Web 控制台、首页实时仪表盘、用户与用户组管理及 OTLP/S3 加密热配置 | 全屏 Vue 3 管理端（公共复用组件库 + 弹框/整页分工）、系统管理 OTLP/S3 动态热配置、60m 网关滑动指标与趋势图 |
| **M7（二期闭环：自定义域名 + 分布式 Cron + 配额强执行 + 审计日志，v0.5.0）** | 已实现并进入真机验收 | 补齐二期规划的自定义独立域名、分布式 Cron 定时任务触发器、用户组配额/节点池授权真实拦截、平台审计日志与废弃节点清理 | 000003 迁移（`app_domains`/`app_crons`/`audit_logs`）、`policy` 配额与节点池强执行、自定义域名网关路由、Redis 防重 Cron 调度器、MCP 13 工具与 Web 全屏管理页 |
| **M8（计费一期：个人账号按量计费 + 每日资源上限防刷）** | 已实现并完成端到端测试（见 [BILLING.md](BILLING.md)） | 落地个人账号按量计费（暂不做充值）：云函数 4 项（GBs/调用次数/出网流量/常驻保活）+ 数据层 3 项（存储容量/RU/WU）、每日资源上限防刷、每小时自动出账与可选欠费拦截开关 | 000004 迁移（4 张计费表）、网关/数据代理/巡检计量采集、小时结算引擎、每日上限实时熔断、个人账单与超管定价/调账页 |
| **M9（云开发核心补齐：云存储 + 静态托管 + 主动告警）** | 已实现并完成线上验收（见 [CLOUD-DEV.md](CLOUD-DEV.md)） | 补齐应用级文件云存储、纯静态/函数同域一体前端托管、监控与计费 Webhook 主动告警通知 | 000005 迁移（4 张新表）、`/data/v1/files` 与 `/files` 直链、静态站点发版与网关同域融合、告警渠道/冷却防重/事件历史、MCP 扩展工具与 Vue 3 管理页 |
| **M9.5（多副本分布式一致性补齐）** | 已验收 | 消除多副本 Hub 进程内残留状态，补齐跨副本配置广播、全局网关指标聚合与多 PG 实例池存储采样 | Redis Pub/Sub 集群事件总线（热配置/计费/静态站点/自定义域名缓存秒级同步）、网关 60 分钟指标 Redis 跨副本聚合、多 PG 租户实例池容量精准采样 |
| **M10（控数分离 + 纯边缘零主库网关 + CC 全网联防 + 排队削峰）** | 已验收上线 | Hub 支持 `FNDECK_ROLE=control` 纯中枢总控，公网可独立部署 1~N 台零主库/零 Redis 边缘网关；Agent 单 Hub 配置自动调度多隧道，内置 CC 清洗全网联防、Docker 双链主机防火墙与有界优先级日志队列 | `000015` 迁移（`edge_gateways`）、`server/cmd/gateway` 与 `internal/edgegateway`（编排自上报/自动发现地址、纯内存快照与 SNI）、全网 IP 黑名单广播、Docker `FNDECK-APP-EGRESS`/`INPUT` 双链防护 |
| **M11（纯 Docker 跨机 `0→N` 多实例 + 万级长连接 + 粘性哈希 + 单入口收敛）** | 已验收上线 | 解除纯 Docker 单实例限制，支持大型项目与实时服务所需的跨机多实例、万级 WebSocket 长连接、粘性分房路由、零停机滚动更新与 O(1) Lua 原子 KV，并统一收敛为单入口边缘网关 | `000016`~`000021` 迁移、Docker 副本池与零停机滚动更新、Hub 跨节点自动扩缩巡检、多通道并行 `yamux` 连接池、WS `Hijack` 零拷贝、Jump Consistent Hash、`/data/v1/endpoints` 自发现、O(1) Lua 原子 KV 与单入口安全收口 |
| **M12+（远期规划清单，按需立项）** | 远期留档规划 | 1. 商业化在线支付插件（应用包月套餐 `000011`~`000014` 已落地，待按需补齐在线充值订单流）；<br>2. 云开发进阶：异步任务队列与失败延时重试、云数据库集合可视化表浏览与导入导出、内置应用终端用户认证服务、同空间函数内网安全互调、托管式长连接推送（Push） | 按业务需求分批评审与立项 |

---

## 2. 分阶段详细任务与验收标准

### M1：核心骨架与纯 Docker 闭环
**开发范围**：
1. **GoFrame v2 脚手架与 PostgreSQL 主库迁移底座**：使用 `gf init` 建立 `server/` 工程，编写首版 `manifest/migrations/*.up.sql` 与 `*.down.sql`（含完整中文表/字段注释），实现独立迁移入口 `cmd/migrate`，通过 `gf gen dao` 与 `gf gen ctrl` 建立标准分层骨架。
2. **Hub 核心底座**：多用户注册/登录、Workspace、RBAC 权限校验、PAT 签发与校验、加密环境变量存储。
3. **隧道与泛域名网关**：`WSS + yamux` 长连接管理、心跳检测、节点池管理、泛域名请求转发与基础 QPS 限流。
4. **Docker Agent（`docker` 驱动）**：`0 ↔ 1` 并发防雪崩唤醒（`singleflight`）、空闲自动停止、常驻模式、强制容器资源与安全隔离参数、实时日志流。
5. **通用运行时（首版）**：`fndeck/runtime-node` 与 `fndeck/runtime-python`（预装高频依赖，启动拉代码包热加载）。
6. **内置轻量数据 API**：基于 PostgreSQL 的 KV 与轻量集合 HTTP 接口（严格按应用 Token 隔离命名空间）。
7. **交互入口**：核心 REST API、10 个 MCP 工具、基础 CLI（`login`、`node`、`app`、`deploy`、`logs`）。

**M1 验收标准（已真机验证通过）**：
- [x] 在全新空 PostgreSQL 数据库上执行 `migrate up` 成功初始化全部表结构与注释，执行 `migrate down` 可干净回滚并再次 `up` 无报错，且 `gf gen dao` 生成代码无手工修改残留。
- [x] 在无公网 IP 的纯 Docker 设备启动 Agent，成功反向连回 Hub 且节点状态在线。
- [x] 两个不同注册用户分别创建同名应用，验证域名互不冲突、彼此无法越权查看/修改对方应用与 KV 数据，且普通用户无法将应用调度到仅超管可见的私有节点池。
- [x] AI 客户端通过 MCP 在 3 轮工具调用内完成：建应用 → 推一段读写 KV 的 Node/Python 代码 → 拿到公网地址请求验证数据读写成功。
- [x] 应用空闲超过设定时间后，Docker 容器真实停止（内存释放）；再次发起并发请求，容器仅启动 1 个实例且全部请求成功返回无 502 丢包。
- [x] 故意推送包含死循环或内存泄漏的测试函数，验证容器被硬限制及时止损，宿主机与同机其他应用不受影响。

---

### M2：K3s + Knative 真弹性与进阶能力
**开发范围**：
1. **K3s Agent（`k3s-knative` 驱动）**：对接 Knative Serving CRD，自动创建 Workspace 隔离命名空间、`ResourceQuota`、`NetworkPolicy`、`Knative Service`。
2. **依赖清单哈希缓存**：支持热加载应用声明额外 `package.json` / `requirements.txt`，按依赖哈希缓存复用，回传装包日志。
3. **自定义镜像轨道**：支持白名单策略下直接部署 OCI 容器镜像（兼容 Docker 与 K3s 两种驱动）。
4. **进阶 PostgreSQL Schema 分配**：开启选项后自动建隔离 Schema 与低权限角色并注入 `DATABASE_URL`。
5. **跨节点池一键迁移**：支持通过改配将同一个热加载应用从 `docker` 池平滑迁至 `k3s-knative` 池，访问域名不变。

**M2 验收标准（已真机验证通过）**：
- [x] 在 K3s + Knative 测试集群接入 Agent，发布热加载应用后无流量自动缩容至 `0` Pod。
- [x] 压测发起高并发请求，验证 Knative 自动从 `0` 扩容至多副本（如 `3～5` 个 Pod），所有副本通过内置数据 API 读写同一份数据无锁库、无错乱。
- [x] 提交带额外依赖的代码包：首次装包成功并记录耗时；修改业务代码不改依赖再次发布，验证命中缓存 `deps_cache_hit=true` 且秒级生效。
- [x] 开启进阶 PG Schema 后，验证应用容器只能读写自身 Schema，尝试访问其他应用 Schema 被数据库权限拒绝。
- [x] 将 M1 在纯 Docker 节点上创建的热加载应用一键切换至 K3s 池，代码零改动且对外访问地址与内置 KV 数据保持连续可用。

---

### M3：Vue 3 只读状态页、安全基线与交付收尾
**开发范围**：
1. **Vue 3 极简只读 Web 状态页（`web/`）**：采用 Vue 3（`<script setup>` + TypeScript + Vite）开发，提供登录查看在线节点池、应用运行状态/副本数、实时日志流（SSE）与脱敏配置概览；构建静态产物可由 Hub 托管或前置反代直接提供。
2. **安全与运维收口**：日志自动脱敏（防误打印密钥）、SSRF 内网网段屏蔽验证、优雅停机、审计日志基础记录。
3. **构建与部署文档**：提供 `linux/amd64` 与 `linux/arm64` 交叉编译脚本、Hub/Agent 容器编排模板（含前置 Nginx/Caddy 泛域名反代与启动迁移流程）、纯 Docker 节点接入指南与 K3s Knative 一键安装指南。

**M3 验收标准（已真机验证通过）**：
- [x] 访问 Vue 3 只读状态页，能实时看到纯 Docker 与 K3s 节点在线状态、应用启停与实时日志流，且无任何密文泄露。
- [x] 从零按部署文档在 Linux K3s 节点与纯 Docker 节点完成部署接入，全部健康检查通过。

---

### M4（二期）：云关系数据库 HTTP SQL + Redis KV 驱动 + 单编排一键启停
**开发范围**：
1. **可插拔 KV 存储驱动（Redis 优先 + PG 降级）**：
   - 抽象统一 `KVStore` 接口，实现 Redis 后端（兼容单机、哨兵、Redis Cluster，Key 使用 `fnd:kv:{app:<app_id>}:<key>` Hash Tag，前缀查询走 `SCAN`，增加单值 256KB 与单应用键数配额）与现有 PG `app_kv` 降级后端。
   - 通过环境变量 `FNDECK_REDIS_URL` 自动切换，`/health` 或日志清晰展示当前 KV 后端类型（不泄露密码）。
2. **云关系数据库 HTTP SQL 代理（方案 A）**：
   - 新增 `POST /data/v1/sql`（单条参数化 SQL）与 `POST /data/v1/sql/batch`（单事务原子批处理）。
   - 使用 Hub 共享连接池 + 事务内 `SET LOCAL ROLE` + `SET LOCAL search_path` + `SET LOCAL statement_timeout` 实现内核级租户隔离，补齐最大返回行数（1000）与单应用并发限流护栏。
   - `PATCH /api/v1/workspaces/{ws}/apps/{app}` 支持对已有应用随时开启 `enable_postgres: true`。
3. **MCP 工具与运行时体验补强**：
   - 新增 MCP 工具 `query_app_sql`，让 AI 可直接对应用独立 Schema 执行建表迁移与查询验证。
   - 补充 Node/Python 云函数零依赖调用 `/data/v1/sql` 的极简示例与可选助手函数。
4. **统一单编排一键部署**：
   - 更新 `server/manifest/docker/docker-compose.example.yaml`：默认一条 `docker compose up -d` 同时拉起 `hub + postgres + redis`（带健康检查与持久化卷），保留极简无 Redis 降级说明与可选 `--profile s3` 扩展样例。

**M4 验收标准（已真机验证通过）**：
- [x] 在测试机使用同一份 `docker-compose` 一条命令同时拉起 `hub + postgres + redis`，全部健康检查通过。
- [x] KV 读写、TTL 自动过期、前缀 `SCAN` 列举在 Redis 后端真实验证通过，且不写入 PG `app_kv` 表；无 Redis 时自动降级到 PG。
- [x] 对已有应用通过 `PATCH` 补开 `enable_postgres: true` 后，使用 `/data/v1/sql` 建表、插入、查询，并用 `/data/v1/sql/batch` 验证中途失败整事务回滚。
- [x] 安全隔离实测：在应用 A 中执行 `SELECT * FROM users`（访问平台主表）、跨 Schema 访问应用 B 的表、`RESET ROLE`、多语句拼接或慢查询 `SELECT pg_sleep(7)`，全部被拦截拒绝且不影响其他应用。
- [x] 压测 20 路并发请求调用 `/data/v1/sql`，验证并发写入全部成功且 PG 活跃连接数被共享连接池稳控在低位。
- [x] AI 通过 MCP `query_app_sql` + `deploy_code` 跑通“自动建表 → 部署接口 → 写入并查回关系数据”端到端闭环。

---

### M5（第二阶段）：Hub 无状态多副本自动扩容 + S3 代码包 + 多 PG 实例池
**实现范围**：
1. 抽离公共 `redisclient`，统一服务于 KV、分布式 Agent 归属路由（`FNDECK_HUB_PEER_URL` + 跨副本控制/业务流量 HMAC 签名转发 + 防环路 `X-Fndeck-Peer-Hop`）与分布式 Lua QPS 限流。
2. 代码包存储抽象 `ArtifactStore` 接口，新增零外部 SDK 依赖的标准 S3 v4 签名客户端（兼容 MinIO / RustFS 及各类标准 S3 对象存储，首次自动建桶），保留本地目录零配置降级。
3. 支持 `FNDECK_PG_TENANT_DSNS` 多 PG 实例池按应用分库与 `FNDECK_PG_READ_REPLICA_DSN` 纯只读 `SELECT` 分流；提供 `server/manifest/deploy/k3s-hub-ha.yaml`（K3s 多副本 + HPA 2~10 自动扩容）。

---

### M9.5（多副本分布式一致性补齐）
**实现范围**：
1. **Redis Pub/Sub 集群事件与缓存失效广播（`clusterbus`）**：通过共享频道 `fnd:cluster:events` 广播热配置变更（`sysconfig.reload`）与计费账户、静态站点、自定义域名缓存失效事件，基于实例 ID 过滤自身回环消息，断线自动退避重连，未配置 Redis 时自动降级为空操作。
2. **网关 60 分钟实时流量指标 Redis 跨副本聚合**：在 `telemetry` 层写入带 Hash Tag 的分钟桶键（`fnd:tel:{m:<minUnix>}:sum` / `lat` / `apps`，兼容 Redis Cluster，90 分钟 TTL），仪表盘 `Snapshot` 优先单次 Pipeline 批量拉取全局聚合结果，无 Redis 时透明回落本地内存窗口。
3. **计费存储采样多 PG 租户实例池适配**：`billing.SampleAllAppStorage` 改为通过 `pgschema.ResolveExecPool(a.PgDsnCipher, true)` 动态解析目标租户 PG 连接池，兼容 `FNDECK_PG_TENANT_DSNS` 分库与只读副本分流。

---

### M10（Hub 控数分离 + 纯边缘零主库网关 + CC 全网联防 + 排队削峰）
**实现范围与验收结果**：
- [x] 新增 `000015` 迁移（`edge_gateways`）与纯边缘零主库进程 `server/cmd/gateway`（`fndeck-gateway`），支持 `FNDECK_ROLE=all|control` 控数分离。
- [x] 边缘网关支持容器编排 `FNDECK_PUBLIC_URL` / `FNDECK_AGENT_WS_URL` / `FNDECK_PEER_URL` 自动上报与本机网卡自动发现，控制台可选覆盖，单 Hub 配置的 Agent 自动根据 `sync_gateways` 建立并行数据隧道。
- [x] 边缘 WAF/CC 清洗封禁恶意 IP 自动去重上报 Hub，防抖合批秒级广播给全部在线边缘网关与全部在线 Agent 实现全网联防；日志采用有界优先级队列（满载保 4xx/5xx、分片匀速、退避回放）削峰上报。
- [x] 纯 Docker Agent 引入 `FNDECK-APP-EGRESS` / `FNDECK-APP-INPUT` 双链 `iptables` 宿主机与出站隔离（最小权限 `cap_add: [NET_ADMIN]`，自动兼容 `nft`/`legacy` 后端）。

---

### M11（纯 Docker 跨机 `0→N` 多实例 + 万级长连接 + 粘性哈希 + 四层 TCP/UDP(KCP) 与 QUIC Datagram）
**实现范围与验收结果**：
- [x] 新增 `000016` 迁移（`app_deployments`、`app_ports` 及 `apps.routing_strategy` / `sticky_key`），自动平滑回填存量应用记录并通过 `up → down → up` 核验。
- [x] 解除纯 Docker `MaxScale=1` 硬锁（支持 `1~20`），落地单机 `0 → N` 副本池、30s 排空零停机滚动更新、多实例聚合日志及 Hub 跨节点自动扩缩巡检（扩容 `15s` / 缩容 `5min` 防抖）。
- [x] Agent ↔ 边缘网关升级为并行多通道 `yamux` 数据池（默认 4 通道）；边缘网关 WebSocket 采用原生 `Hijack()` 零拷贝直通、普通 HTTP 复用共享 `Transport` 与 32KB 缓冲池，长连接并发配额独立（默认 `50000`）。
- [x] 边缘网关落地 Jump Consistent Hash 粘性路由（`query:*` / `header:*` / `cookie:*` / `client_ip`）与四层裸 TCP/UDP(KCP) 端口池（`FNDECK_L4_PORT_RANGE`），NAT 节点基于 `quic-go` RFC 9221 Unreliable Datagrams（`FNDECK_QUIC_ADDR`）实现无队头阻塞穿透；同步上线 `/apps/{app}/endpoints`、`/apps/{app}/ports`、`/data/v1/endpoints` 与前端多实例管理面板，完成生产发布与实测核验。
- [x] **高并发实时联机收口增强（`000017` 迁移）**：补齐边缘网关→Agent 实例级精准路由（`X-Fndeck-Instance` / `?instance_id=` 跨应用归属校验 + `ProxyHeader.sticky_key` 同机多副本 Jump Consistent Hash + HTTP Keep-Alive 连接池防串容器隔离）、单实例 `concurrency` 上限放开至 `50000`、容器自动注入 `FNDECK_NODE_UID` / `FNDECK_INSTANCE_ID` 与可配优雅排空（`drain_grace_sec` + `/__drain` 提前通知）、容器显式 `nofile=65535` 与自适应 `PidsLimit`、边缘网关与算力节点 `region` 同区亲和调度（跨区自动回退且 `consistent_hash` 保持全局防脑裂）、超管受控数据节点与 `FNDECK_EGRESS_ALLOW_ENDPOINTS` 内网白名单以及 `secguard` 可信代理 + 标准 CDN 源 IP 头防伪造识别。
- [x] **运行时依赖与自定义 OCI 镜像收口（`000018` 迁移）**：新增 `app_releases.command_json` 持久化镜像覆盖启动命令；修复纯 Docker 节点上 Node.js ESM 第三方 npm 依赖加载问题（`node_modules` 双挂载 + Node 22 `module.registerHooks` 兜底）；区分 `code` 与 `image` 轨道沙箱策略（`image` 轨道提供可写根文件系统与最小必需 Linux Capability，不破坏常规基础镜像初始化脚本），同时补齐无 tag 镜像默认 `:latest` 补全、容器秒退快速感知与跨池迁移部署记录同步。
- [x] **细粒度应用协作与 PAT/MCP 跨空间体验补齐（`000019` 迁移）**：新增 `app_members` 表支持单应用级直接协作者（`developer` / `viewer`，不暴露同空间其他应用）；新增 `/api/v1/users/search` 按昵称/用户名/邮箱模糊搜索选人与移除工作空间成员接口；新增 `PATCH /api/v1/tokens/{id}` 支持既有 PAT 在「全部有权访问的工作空间」与「单空间限定」间原地切换，新建 PAT 默认全空间生效，并新增 MCP 工具 `list_workspaces`（共 12 个核心工具）打通多工作空间 AI 协作闭环。
- [x] **容器版本不停机多实例滚动更新加固**：纯 Docker 驱动落地严格「先启新、健康就绪再停旧」逐个滚动替换（`maxSurge=1, maxUnavailable=0`、串行发版防重、`MinScale=0` 在跑旧容器热接管、首副本失败零污染回滚与 `deploy_image` 同标签 `PullAlways` 强制拉取）；Hub 升级跨节点「首节点金丝雀验证 → 逐批滚动推进」并在旧版本在线时保护 `apps.status` 不被失败发版误覆写；K3s/Knative 驱动补齐 `readinessProbe`、`imagePullPolicy` 与新 Revision `observedGeneration`/`Ready` 轮询校验。
- [x] **内置 KV 性能与原子并发全面升级（`000020` 迁移）**：彻底移除 Redis KV 新建键全量 `SCAN` 与 1 万键硬上限，改由同槽位 `fnd:kvmeta:{app:<id>}:bytes` + 4 段极短 O(1) Lua（`EVALSHA` 1 次 RTT）按总容量字节与 RU/WU 调用次数计量限额（仅触顶冷却期后按需精准校准 TTL 过期空间）；`FNDECK_DATA_TOKEN` 鉴权增加 60s 内存 TTL 缓存与 `clusterbus` 跨副本失效广播消除高频 PG 查询；双后端统一补齐 `version` 乐观锁 CAS、`nx` 租约锁、`PATCH /kv/{key}` 字段级原子合并、`POST /kv/{key}/incr` 原子增减与 `DELETE ?expected_version` 安全解锁（冲突返回 HTTP `409`）。
- [x] **单入口安全收口（`000021` 迁移）**：基于降低公网暴露面与规避宿主机/网关端口冲突的考虑，彻底移除四层裸 TCP/UDP 公网端口池（`app_ports` 表、`FNDECK_L4_PORT_RANGE`、`/apps/{app}/ports` 接口、前端端口管理面板）与 QUIC Datagram UDP 隧道（移除 `quic-go` 依赖），全平台统一收敛至单一 HTTP / HTTPS / WebSocket 边缘入口；完整保留纯 Docker/K3s 跨机多实例、粘性一致性哈希、WebSocket 零拷贝、多通道 `yamux` 隧道、零停机滚动更新与 `/data/v1/endpoints` 实例自发现能力。
- [x] **PostgreSQL 直连计费与欠费自动封号闭环（`000022` 迁移）**：为 `billing_plans` 新增 `allow_pg_direct` 套餐级直连门禁（免费版默认关闭不注入 `DATABASE_URL` 且不放行 Docker PG 端口，付费套餐默认开启且超管可热调）；新增 `pg_direct_meter.go` 按分钟采样 PG 原生统计视图 `pg_stat_user_tables`（含主库与独立只读从库）折算 RU/WU 并扣除 `/data/v1/sql` 抵扣量防双算，同步写入账单与 OTLP 费用明细；新增 `pg_direct_guard.go` 联动欠费、冻结、套餐超限与防刷日总量超限自动 `ALTER ROLE NOLOGIN` 踢断直连，并在调账解冻、升级套餐或额度重置后自动 `LOGIN` 解锁（跨池迁移冻结期间自动跳过）；同步绘制高清 SVG 架构图并重构详尽版 `README.md`。

---

## 3. 前置环境准备清单（动工前确认）

进入 M1/M2 开发与验证前，需要具备以下基础资源：
1. **一个可控域名与泛域名解析**：例如 `*.fn.<你的域名>` 解析至部署 Hub 的前置反代服务器（Nginx/Caddy 配置泛域名 HTTPS 证书）。
2. **一台部署 Hub 的 Linux 主机**：具备公网入口，运行 Hub 二进制与 PostgreSQL 实例（兼供元数据、内置数据层与进阶 PG Schema 使用）。
3. **两类验证节点**：
   - 纯 Docker 验证节点（NAS 或测试 Linux Docker 主机）
   - K3s 验证节点（安装 K3s + Knative Serving + Kourier，用于 M2 真实验收）
4. **私有或公共容器镜像仓库**：用于存放 `fndeck/hub`、`fndeck/agent`、`fndeck/runtime-node`、`fndeck/runtime-python` 镜像。
