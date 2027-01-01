# fndeck REST API、内置数据接口与 MCP 契约

> 文档状态：已同步当前生产实现（迁移 `000024`；含纯边缘单入口网关自上报、纯 Docker 跨机多实例与粘性路由、运行期 `/data/v1/endpoints` 自发现、O(1) Lua 原子 KV 与 Token 内存缓存、PG/Redis 纯代理收敛与托管数据节点 Agent 就近数据代理、单条 SQL 1-RTT 直跑与内存缓存优化、应用级协作者与用户搜索、PAT 作用空间动态调整、SQL 代理安全护栏、云存储与 MCP 全链路分片上传与完整 13 个 MCP 工具集）  
> 目标：统一定义面向开发者/CLI 的 REST API、面向 AI 的 MCP 工具集，以及面向项目代码的内置数据与服务发现 API 契约。  
> 实现约定：全部 REST 接口按 GoFrame v2 规范在 `server/api/*/v1/*.go` 定义请求/响应结构体（含 `g.Meta` 路由、HTTP 方法与 `v:` 校验规则），通过 `gf gen ctrl` 生成接口与控制器骨架，并使用 GoFrame 标准响应中间件统一包装返回。

---

## 仪表盘资源查询

`GET /api/v1/dashboard` 沿用现有身份与工作空间 `ws`。`minutes` 控制当前网关的请求统计，服务器资源使用独立的 `resource_minutes`（15、60、360、1440，默认 60）。省略 `resource_uid` 查询可见服务器汇总，指定时仅返回该服务器的历史；无法访问的标识不返回监控数据。

- `resources[]`：当前授权范围内的服务器快照，包含 `uid`、`name`、`pool`、`online`、`time` 和 `metrics`。切换服务器不改变列表范围。
- `resource_series[]`：按时间升序的 `{time, metrics}`，时间为 Unix 秒。短窗口按分钟展示，6 小时与 24 小时降采样。缺失指标不是零，空桶不插值。多节点使用率与负载取有读数节点的均值，吞吐速率按节点合计。
- `app_statuses`：当前可见应用按实际状态统计的数量，休眠和部署中不视为异常。

资源历史从新版 Agent 接入后开始累积，最多保留 24 小时。Redis 保存跨 Hub 历史，内存模式重启后重新累积。最新快照复用 `nodes.metrics_json`，无新增表。指标单位、部署要求见 [通信协议](PROTOCOL.md)。

## 1. 认证与鉴权体系

### 1.1 两类访问凭据
1. **用户会话令牌（JWT）**：供 Web 只读状态页与账号管理接口使用，通过 `POST /api/v1/auth/login` 获取。
2. **个人访问令牌（PAT，前缀 `fnd_`）**：供 AI 客户端（MCP）与 CLI 工具使用，在请求头以 `Authorization: Bearer fnd_xxxx` 传递。
   - 每个 PAT 明确绑定：`user_id`、`workspace_id`（可限定单个空间）、`scopes`（权限集合，如 `apps:read`、`apps:write`、`logs:read`、`env:write`、`kv:read`）、`expires_at`。

### 1.2 账号与空间基础接口
| 方法 | 路径 | 说明 | 权限要求 |
| :--- | :--- | :--- | :--- |
| `POST` | `/api/v1/auth/register` | 注册新用户（受全局注册开关与 Casdoor 策略控制），自动创建个人空间 | 公开 |
| `POST` | `/api/v1/auth/login` | 邮箱/用户名密码登录，签发 JWT（开启 Casdoor 且关闭普通用户本地登录时仅超级管理员可用） | 公开 |
| `GET` | `/api/v1/auth/config` | 获取登录页公开认证策略（站点标题、自助注册开关、Casdoor 开关与普通用户本地登录开关） | 公开 |
| `GET` | `/api/v1/auth/casdoor/authorize` | 签发防 CSRF state 并返回 Casdoor OAuth2 授权跳转地址 | 公开 |
| `POST` | `/api/v1/auth/casdoor/callback` | 校验 OAuth2 回调并换取 Casdoor 身份，按相同邮箱（大小写无关）自动绑定已有本地账号或按配置建号后签发 JWT | 公开 |
| `PATCH` | `/api/v1/auth/me` | 修改当前登录用户个人资料（用户名、显示昵称、邮箱、头像地址与登录密码，用户名变更自动下发新 JWT） | 已登录（仅 Web JWT） |
| `POST` | `/api/v1/auth/me/avatar` | 上传当前登录用户头像图片（支持 PNG/JPEG/WebP/GIF，最大 1MB，写入统一对象存储/本地卷） | 已登录（仅 Web JWT） |
| `GET` | `/api/v1/auth/avatars/{filename}` | 读取站内上传的用户头像图片（严格文件名白名单与强缓存） | 公开 |
| `GET` | `/api/v1/workspaces` | 列出当前用户所属工作空间与角色（含仅以单应用直邀协作者身份访问的空间，角色标记为 `app_collaborator`） | 已登录 |
| `GET` | `/api/v1/users/search` | 按昵称（`display_name`）、用户名或邮箱模糊搜索可添加的已启用协作者用户（返回脱敏邮箱，单次最多 20 条） | 已登录 |
| `POST` | `/api/v1/workspaces/{ws}/members` | 邀请成员或更新角色（支持优先传搜索选中的 `user_id` 或 `account`，角色：`workspace_owner` / `developer` / `viewer`） | `workspace_owner` |
| `DELETE` | `/api/v1/workspaces/{ws}/members/{userId}` | 移除指定工作空间成员（禁止移除空间原始所有者） | `workspace_owner` |
| `POST` | `/api/v1/tokens` | 创建 PAT（默认作用域为全部有权访问的空间，可选限定单空间——同时支持整空间成员空间与单应用协作空间；明文仅创建时返回一次） | 已登录（仅 Web JWT） |
| `PATCH` | `/api/v1/tokens/{id}` | 动态修改已有 PAT 的作用空间范围（传空 `workspace_slug` 即切换为全部空间，也支持限定单应用协作空间，免重新生成配置） | 本人或超管（仅 Web JWT） |
| `DELETE` | `/api/v1/tokens/{id}` | 吊销指定 PAT | 本人或超管（仅 Web JWT） |

---

## 2. 平台管理与节点池接口

| 方法 | 路径 | 说明 | 权限要求 |
| :--- | :--- | :--- | :--- |
| `POST/DELETE` | `/api/v1/admin/node-pools[/{id}]` | 创建/更新（传入 `id` 支持原地修改 `slug` 不新增）或删除空计算节点池（池下仍有节点或应用时拒绝） | `super_admin` |
| `POST` | `/api/v1/admin/nodes/bootstrap-token` | 签发 Agent 接入令牌并登记新节点（指定归属节点池、名称、所属地域 `region`、架构与直连地址） | `super_admin` |
| `POST` | `/api/v1/admin/nodes/{id}/bootstrap-token` | 再次获取尚未连接成功节点的接入令牌与编排（支持主动重置；首次连接成功后自动焚毁密文并禁止回显） | `super_admin` |
| `PUT` | `/api/v1/admin/nodes/{id}` | 修改计算节点配置（节点名称、所属地域 `region`、归属节点池、CPU 架构、直连入口地址；修改 `region` 即时触发边缘网关亲和重调度；已绑定应用或在线时保护底层驱动类型不被误改） | `super_admin` |
| `POST` | `/api/v1/admin/nodes/{id}/drain` | 开启/取消算力节点排空维护（`draining=true/false`），开启后阻断新应用调度与边缘入口流量，并可选 `evict_apps=true` 将本节点应用零停机平滑驱逐至同池其他在线节点（支持指定 `target_node_id` 或自动均衡挑选，不中断业务与数据） | `super_admin` |
| `GET/POST` | `/api/v1/admin/gateways` | 列出全部已纳管的独立边缘入口网关（实时返回生效地址与来源、`active_conns`、`active_long_conns`、`connected_agents`），或注册新边缘网关并一次性签发 `fng_` 接入令牌（仅 `name` 必填，`agent_ws_url`/`public_url`/`peer_url` 均可留空以自动采用网关容器编排上报或网卡自动发现地址） | `super_admin` |
| `GET` | `/api/v1/admin/gateways/{id}/detail` | 查看单台边缘入口网关运行详情（实时控制隧道状态、生效 Agent 隧道地址及来源、宿主机多 IP 池、活跃长连接、日志队列水位与当前已连入该网关的算力节点清单） | `super_admin` |
| `PUT/DELETE` | `/api/v1/admin/gateways/{id}` | 更新边缘网关名称/区域/权重/可选覆盖地址/排空状态并即时触发 Agent 调度同步，或移除网关并断开连接 | `super_admin` |
| `POST` | `/api/v1/admin/gateways/{id}/drain` | 一键切换边缘网关排空维护状态（网关 `/health` 即时返回 `503` 且通知 Agent 摘除隧道） | `super_admin` |
| `POST` | `/api/v1/admin/gateways/{id}/reset-token` | 重置边缘网关接入令牌并主动断开旧会话 | `super_admin` |
| `POST` | `/api/v1/admin/nodes/{id}/upgrade` | 触发单台在线算力节点 Agent 在线自更新（多节点计算池内自动先排空并将本节点应用零停机驱逐至同池健康节点，升级重连后自动恢复调度；单节点池原地重建，Docker 短命 Helper 安全回滚重建 / K3s Deployment 滚动升级） | `super_admin` |
| `POST` | `/api/v1/admin/nodes/upgrade-all` | 触发全部待更新在线算力节点金丝雀顺序滚动更新（每台先自动排空驱逐应用、升级重连并自动恢复调度后再推进下一台，排空或恢复失败自动熔断） | `super_admin` |
| `POST` | `/api/v1/admin/gateways/{id}/upgrade` | 触发单台在线边缘网关平滑自更新（多台网关下自动先排空 `/health=503`、等待前置反代摘流与活跃长连接归零上限后再重建，重连后自动恢复接流；支持多 Hub 跨副本转发） | `super_admin` |
| `POST` | `/api/v1/admin/gateways/upgrade-all` | 触发全部待更新在线边缘网关顺序滚动更新（每台先排空摘流与长连接等待、确认重连恢复后再推进下一台） | `super_admin` |
| `GET/PUT` | `/api/v1/admin/auto-update/config` | 查询或保存并热生效算力节点与边缘网关自动更新策略（含多 Hub 版本共识门禁状态、集群全部已登记 Hub 实例在线/排空/候选通讯地址池 `peer_urls`/直连隧道明细 `hub_instances`、Agent/Gateway 开关、巡检周期、金丝雀等待上限、60s 长连接排空上限、10s 网关摘流缓冲、可选维护时间窗与单副本忙碌延后保护） | `super_admin` |
| `POST` | `/api/v1/admin/hubs/join-token` | 签发新 Hub 副本一次性集群加入令牌（`fnh_` 前缀，10 分钟过期、用完即焚，返回引导 Hub 地址池与预期副本数，供新 Hub 零手抄 `.env` 极简入群） | `super_admin` |
| `GET` | `/api/v1/admin/hubs/detail` | 按 `?id=<hubId>` 查看单个 Hub 控制面节点详情（含自定义与原始系统主机名、集群最新版本对比、多 IP 候选池与直连算力节点/边缘网关清单） | `super_admin` |
| `PUT` | `/api/v1/admin/hubs/update` | 编辑 Hub 控制面节点的自定义主机名、所属地域与备注，加密持久化于主库并通过集群事件总线秒级同步至全集群副本 | `super_admin` |
| `POST` | `/api/v1/admin/hubs/drain` | 切换指定 Hub 控制面节点的排空维护状态（`draining=true` 时目标副本 `/health` 即时返回 503 供上游反代摘流，跨重启持久生效） | `super_admin` |
| `DELETE` | `/api/v1/admin/hubs` | 按 `?id=<hubId>` 删除已停机离线的 Hub 控制面节点记录与残留元数据（拒绝删除当前响应或仍在线心跳中的 Hub） | `super_admin` |
| `POST` | `/internal/cluster/join` | 新 Hub 启动时凭一次性 `join_token` 换取集群共享 PG/Redis 候选地址池与核心密钥（受防爆破守卫与 Redis 原子 `GETDEL` 用完即焚保护） | 一次性入群令牌 |
| `GET` | `/api/v1/admin/settings` | 读取系统动态配置快照（平台基础策略 / 防刷保护 / OTLP / S3 / Casdoor，敏感密钥脱敏，附平台今日防刷消耗汇总） | `super_admin` |
| `PUT` | `/api/v1/admin/settings/otlp` | 保存并热生效 OTLP 日志与指标上报配置（独立 `stream_name` 字段指定日志流名，对应 OpenObserve 的 `stream-name` 请求头，兼容旧版自定义 Headers 中的同名项；统一异步批量上报云函数、定时任务、静态托管、数据读写与云存储四类扣费事件，超过 1KB 自动 gzip 压缩并附带 `fndeck.user_id`、`fndeck.workspace_id`、`fndeck.app_id` 归属属性） | `super_admin` |
| `GET` | `/api/v1/workspaces/{ws}/apps/{app}/access-stats` | 通过 Hub 代理直接向 OpenObserve 执行租户隔离 SQL 聚合，返回应用在 `15m`/`1h`/`6h`/`24h`/`7d` 内的分类汇总、趋势分桶与流量/耗时/读写 Top 10 费用去向榜 | `viewer` + `logs:read` |
| `GET` | `/api/v1/workspaces/{ws}/apps/{app}/access-logs` | 通过 Hub 服务端代理查询当前应用历史扣费与访问明细（支持时间窗、分类、状态码、关键词与分页），服务端强制注入应用与用户归属过滤，不向浏览器暴露观测台凭据 | `viewer` + `logs:read` |
| `PUT` | `/api/v1/admin/settings/anti-abuse` | 保存并热生效平台防刷保护配置（独立于计费开关，支持配置平台全局总上限与单用户统一上限 5 项高频指标并广播多副本） | `super_admin` |
| `PUT` | `/api/v1/admin/settings/casdoor` | 保存并热生效 Casdoor 单点登录配置（AES-256-GCM 加密存库并广播多副本） | `super_admin` |
| `POST` | `/api/v1/admin/settings/casdoor/test` | 探测 Casdoor OIDC 发现端点连通性与证书格式 | `super_admin` |
| `GET` | `/api/v1/nodes` | 查看当前空间有权调度的在线节点池及健康概览（附算力节点实时 CPU/内存/磁盘摘要） | `viewer+` |
| `GET` | `/api/v1/nodes/{id}/detail` | 查看单台算力节点的完整心跳资源指标、历史趋势曲线与同池托管应用状态 | `viewer+` |
| `GET` | `/api/v1/data-pools` | 列出当前空间有权使用的 PG / Redis 数据池及数据节点概览（脱敏主机摘要与绑定应用数） | `viewer+` |
| `POST/DELETE` | `/api/v1/admin/data-pools[/{id}]` | 创建/更新/删除 PG 或 Redis 数据资源池（支持可见策略与平台默认池标记） | `super_admin` |
| `POST/PUT/DELETE` | `/api/v1/admin/data-nodes[/{id}]` | 纳管/更新/移除 PG 或 Redis 数据节点（支持单机、主从读写分离、Sentinel 哨兵、Cluster 集群，连接串加密存库；移除算力托管节点默认同步彻底清理宿主机容器及数据卷不留残留，可选 `keep_container` 跳过离线宿主机清理） | `super_admin` |
| `POST` | `/api/v1/admin/data-nodes/test` | 实时探测新建连接串或已有数据节点的连通性与延迟，并自动刷新节点在线状态 | `super_admin` |
| `POST` | `/api/v1/admin/data-nodes/{id}/member-compose` | 自动复用已有 PG 主库或 Redis 哨兵/分片集群的加密凭据与主节点信息，生成新成员的 `docker-compose.yml` 编排 | `super_admin` |
| `POST` | `/api/v1/admin/data-nodes/{id}/join-member` | 实时探测新启动的集群成员（执行 PG 只读流复制校验、Redis 哨兵核验或 Cluster 自动 `CLUSTER MEET`/分槽/副本挂载），并自动合并写入原节点连接串 | `super_admin` |
| `GET` | `/api/v1/data-nodes/{id}/detail` | 并发采集 PG / Redis 集群各真实成员的实时状态、角色/槽位、CPU（Redis 进程 CPU 或关联同机算力节点宿主机 CPU）、内存/连接、复制延迟、PG 活跃会话及绑定应用空间占用 | `viewer+` |
| `POST` | `/api/v1/admin/data-nodes/{id}/remove-member` | 从已有 PG 主从或 Redis 哨兵/分片集群单独移除指定成员（托管成员默认同步彻底删除宿主机容器及数据卷不留残留，可选 `keep_container` 跳过离线宿主机清理；PG 自动切回单机；Redis Cluster 校验无持有槽位并执行 `CLUSTER FORGET` 后从入口剔除） | `super_admin` |
| `POST` | `/api/v1/admin/data-nodes/{id}/switch-role` | 在线切换 Redis Cluster 指定成员角色（0 槽位主分片通过 `CLUSTER REPLICATE` 秒切为从副本；从副本通过 `CLUSTER FAILOVER` 安全提升为主分片） | `super_admin` |
| `POST` | `/api/v1/admin/data-nodes/provision` | 通过在线 Docker 算力节点一键自动部署并纳管 PG / Redis 托管节点（仅需选目标算力节点与端口，`host` 可留空由 Hub 自动从该节点上报的多 IP 池优选可达 IP，自动生成强密码、挂载独立数据卷、探测就绪并加密入池） | `super_admin` |
| `POST` | `/api/v1/admin/data-nodes/{id}/provision-member` | 通过在线 Docker 算力节点一键自动扩容 PG 只读从库或 Redis 哨兵/分片集群新成员（仅需选目标算力节点与端口，`host` 与 `primary_repl_host` 均留空自动优选——接入 IP 自动取全网可达地址，PG 主从同局域网自动走内网高速复制） | `super_admin` |
| `POST` | `/api/v1/admin/data-nodes/{id}/update-managed` | 在线修改算力托管 PG / Redis 节点的运行参数（内存上限/淘汰策略/AOF/最大连接数/端口/镜像）及在线切换部署模式（如 `standalone` ↔ `sentinel` ↔ `cluster`，保留数据卷原地无损重建） | `super_admin` |
| `POST` | `/api/v1/admin/data-nodes/{id}/migrate-apps` | 将源数据集群下绑定的全部或指定应用平滑迁移至同引擎目标集群（支持同数据池跨版本集群升级如 PG 16 → PG 19、Redis 7 → Redis 8 或跨同引擎池；默认自动将源集群设为 `draining` 排空，后台串行复用逐表校验与失败回退引擎，算力容器不搬家） | `super_admin` |
| `GET` | `/api/v1/admin/data-nodes/{id}/migrations` | 查询指定数据集群作为源或目标的近期应用平滑迁移进度、阶段状态、运行中数量与完整日志 | `super_admin` |

---

## 3. 应用与发版 REST API

所有应用资源均严格归属工作空间 `/api/v1/workspaces/{ws}/apps`：

| 方法 | 路径 | 说明 | 权限要求 |
| :--- | :--- | :--- | :--- |
| `POST` | `/apps` | 创建迷你应用（Web 管理台会话支持任选套餐与超额按量开关；**PAT/MCP 调用仅允许创建免费套餐且关闭超额按量 `overage_payg=false` 的应用**，付费套餐须在网站管理台操作） | `developer+`（付费套餐仅 Web JWT） |
| `GET` | `/apps` | 列出空间内应用、公网 URL、状态与当前副本数 | `viewer+` |
| `GET` | `/apps/{app}` | 查看应用详情、版本历史、配额与存储连接状态 | `viewer+` |
| `GET` | `/apps/{app}/usage-overview` | 查询应用自然月与今日的四栏资源概况（云函数、云数据库、内置云存储、前端网页托管）及生效防刷上限 | `viewer+` |
| `PATCH` | `/apps/{app}` | 修改扩缩容策略（纯 Docker 与 K3s 均支持 `1~20` 多实例）、路由策略（`least_conn`/`round_robin`/`consistent_hash` + `sticky_key`）、访问控制与**后期补开独立 PG Schema（`enable_postgres: true`）** | `developer+` |
| `GET` | `/apps/{app}/endpoints` | 查询应用跨节点多实例分布、逐容器实时连接数与在线边缘网关主机列表（另提供运行期免 JWT 入口 `GET /data/v1/endpoints`，凭 `FNDECK_DATA_TOKEN` 供大厅/匹配服自发现） | `viewer+` / 数据令牌 |
| `POST` | `/apps/{app}/migrate` | 发起应用跨节点池异步一键迁移（仅需传 `target_pool_slug`，系统自动匹配目标 PG/Redis 数据节点，迁移中锁定写操作，出错自动重试最多 3 次，重试耗尽自动回退且不丢失源数据） | `developer+` |
| `GET` | `/apps/{app}/migrations` | 查询应用当前进行中的迁移任务实时进度/阶段日志以及历史迁移审计记录 | `viewer+` |
| `GET/POST/DELETE` | `/apps/{app}/members[/{userId}]` | 查询、添加/更新或移除单个应用的直接协作者（`developer` / `viewer`），仅授予当前应用访问权限且不暴露同空间其他应用 | `viewer+` / `workspace_owner` |
| `DELETE` | `/apps/{app}` | 彻底销毁应用并自动回收容器、代码包、KV、独立 PG Schema/角色、云存储、静态托管、环境变量、域名证书、定时任务与残留锁/缓存 | `workspace_owner` |
| `POST` | `/apps/{app}/releases/code` | 上传代码包与可选依赖清单触发热加载发版（支持 `files` 内联映射、`file_uploads` 单文件分片映射或通过短效直传通道获得的 `upload_id`） | `developer+` |
| `PUT/POST` | `/internal/deploy-uploads/{uploadId}` | 短效一次性上传直传入口（HMAC 签名校验、支持 `code`/`static` 压缩包与 `file` 任意单文件、单次最大 64MB、无需长期 PAT、消费后即焚；支持整包直传或按分片上传：`?part=1..N` 单片上限 16MB、推荐 512KB，支持乱序与重试幂等覆盖，完成后调用 `?complete=1&total_parts=N[&sha256=...]` 并发拉片合并并后台异步清理分片） | 签名直链 |
| `POST/PUT/DELETE` | `/data/v1/files/multipart[|/complete]`、`POST /data/v1/files/presign`、`PUT/POST/DELETE /files/uploads/{token}` | 应用运行期仿 S3 云存储分片上传与浏览器预签名直传（单次直传上限 100MB，S3 原生零拷贝 Multipart / 本地流式分片单文件硬上限 2GB；当应用套餐对云存储空间有限制时，`max_total_bytes`/`max_direct_put_bytes` 自动收敛为实时剩余空间并在初始化、逐片上传及合并后 HeadObject 实测三阶段阻断超传；下载走零内存流式直出并支持 HTTP `Range` 206）：S3 后端且分片 `>=5MiB` 自动直通 S3 原生零拷贝 Multipart（返回 `ETag`、百毫秒级合并）；小分片走 8 并发拉片 + 一次直写目标对象 + 后台异步清理；`/data/v1/files/presign` 优先使用公网域名签发带 CORS 的预签名直传链接供浏览器直传 Hub 绕开业务容器代理，且分片过程请求免计写操作次数 | 数据令牌 / 预签名直链 |
| `POST` | `/apps/{app}/releases/image` | 提交自定义镜像地址与启动参数发版（需开启对应权限） | `developer+` |
| `GET` | `/apps/{app}/releases/{release}/files` | 按发布版本 ID（非版本号）读取该应用代码归档，返回 `release` 摘要和按路径排序的 `files` 列表。每项含 `path`、原始字节数 `size`、`binary` 和 `content`（文本为 UTF-8，二进制为无前缀 Base64） | `viewer+` |
| `POST` | `/apps/{app}/rollback` | 回滚到指定或上一个稳定版本 | `developer+` |
| `PUT` | `/apps/{app}/env` | 批量新增/更新/删除加密环境变量（默认 `apply=true` 保存后自动触发当前活跃版本零停机滚动生效，休眠应用仅刷新冷备壳不唤醒；仅返回键名与 `applied`/`apply_message`，不回显明文） | `developer+` |
| `GET` | `/apps/{app}/logs` | 查询最近 N 行运行日志或装包日志（支持 `node_uid` / `instance` 精准按节点或副本筛选，多实例默认自动汇总前缀） | `viewer+` |
| `GET/POST/PATCH/DELETE` | `/apps/{app}/domains[/{domainId}]` | 绑定、启停或解绑应用自定义独立域名，支持按域名开关 HTTPS 并上传/加密保存 TLS 证书（支持原生 SNI 热加载，永不回显私钥明文） | `developer+` |
| `GET/POST/PATCH/DELETE` | `/apps/{app}/crons[/{cronId}]` | 管理应用标准 5 段 Cron 定时任务触发器 | `developer+` |
| `POST` | `/apps/{app}/crons/{cronId}/run` | 立即手动触发一次指定定时任务并返回状态码、耗时与响应预览 | `developer+` |
| `GET/PUT/DELETE` | `/apps/{app}/kv[/{key}]` | 管理台调试读取、写入或删除应用内置 KV（列表预览硬上限 50 条，单条 >2KB / 整页 >256KB 自动截断预览并返回 `truncated_keys`，编辑大值时调用 `GET /apps/{app}/kv/{key}` 按需拉取完整值；Redis 扫描上限 500 键） | `viewer+` / `developer+` |
| `POST` | `/apps/{app}/sql` | 管理台在应用独立 PG Schema 中执行参数化 SQL 预览（强制限制最多 `LIMIT 50`：未写 `LIMIT` 自动追加 `LIMIT 50`，超过 50 / `LIMIT ALL` / 参数化 `$N>50` 强制改写为 50，且行扫描器二次硬截断） | `developer+` |
| `DELETE` | `/api/v1/admin/nodes/{id}` | 移除已下线或废弃的计算节点（仍绑定应用时拒绝并提示先迁移） | `super_admin` |
| `GET` | `/api/v1/admin/audit-logs` | 查询平台关键操作脱敏审计日志（支持按动作/资源类型/操作人筛选） | `super_admin` |

### 3.1 多实例路由策略与实例自发现契约

1. **配置多实例弹缩与粘性路由（`PATCH /api/v1/workspaces/{ws}/apps/{app}`）**：
   - 请求示例：
     ```json
     {
       "routing_strategy": "consistent_hash",
       "sticky_key": "query:room_id",
       "scale_config": { "min_scale": 2, "max_scale": 2, "concurrency": 5000, "idle_timeout": 300, "drain_grace_sec": 60 }
     }
     ```
   - `routing_strategy` 支持 `least_conn`（默认最少连接）、`round_robin`（轮询）、`consistent_hash`（跨机+同机实例级 Jump Consistent Hash 粘性路由）；支持通过 `X-Fndeck-Instance` 或 `?instance_id=` 精准定向 `r0` / `<node_uid>/r0`；
   - `sticky_key` 支持 `query:<参数名>`、`header:<请求头名>`、`cookie:<Cookie名>`、`client_ip`；`concurrency` 上限 `50000`，`drain_grace_sec` 范围 `5~300`（发版排空先推送 `POST /__drain`）。
2. **查询跨节点实例分布与网关入口（`GET /api/v1/workspaces/{ws}/apps/{app}/endpoints`）**：
   - 返回 `{ routing_strategy, sticky_key, deployments[], gateway_hosts[] }`，其中 `deployments[]` 包含每台算力节点的 `node_uid`、`node_name`、`desired_replicas`、`max_replicas`、`ready_replicas`、`active_conns`、`draining` 及逐容器实例清单 `endpoints[]`（含 `instance_id`、`container`、`active_conns`、`local_port`）。

---

## 4. 内置轻量数据层契约（供迷你项目运行期调用）

### 4.1 默认档：内置 KV（支持 Redis / PG 双后端）与轻量集合 HTTP API
容器内代码无需安装数据库驱动，直接使用 `FNDECK_DATA_URL` 与 `Authorization: Bearer $FNDECK_DATA_TOKEN` 即可读写数据，天然支持 K3s 多副本并发：

- **KV 键值操作（适合缓存、配置、分布式租约锁、房间态字段与原子计数器；配置 `FNDECK_REDIS_URL` 后自动走 Redis/Cluster O(1) Lua `EVALSHA`，否则降级 PG 事务保持一致语义；按应用总字节容量与 RU/WU 调用次数计量，取消键数量硬上限与新建键 `SCAN`；`FNDECK_DATA_TOKEN` 鉴权走 60s 内存缓存 + 集群失效广播零 PG 查询）**：
  - `GET /data/v1/kv/{key}` — 读取单个键（返回 `value`、`version`、`expires_at`、`updated_at`）
  - `PUT /data/v1/kv/{key}` — 写入 JSON 值（支持 `ttl_seconds` 自动过期、`nx: true` 分布式租约锁/防重、`expected_version` 乐观锁 CAS；锁或版本冲突统一返回 HTTP `409`）
  - `PATCH /data/v1/kv/{key}` — 原子合并或移除 JSON 对象顶层字段（`fields`、`remove_fields`、可选 `expected_version` 与 `ttl_seconds`，防多实例整块覆盖踩踏）
  - `POST /data/v1/kv/{key}/incr` — 原子整数增减计数器（`delta` 支持正负数、可选 `ttl_seconds`，返回最新整数值与版本号）
  - `DELETE /data/v1/kv/{key}` — 删除键（支持可选查询参数 `?expected_version=N` 原子安全解锁，版本不匹配返回 HTTP `409`）
  - `GET /data/v1/kv?prefix=xxx&limit=50` — 按前缀列举（Redis 后端采用增量 `SCAN` + Hash Tag，不阻塞主线程）
- **轻量集合/表操作（适合留言板、存档、表单记录，底层 PG JSONB）**：
  - `POST /data/v1/collections/{col}/items` — 插入一条 JSON 文档（自动生成 `id`、`created_at`、`updated_at`）
  - `GET /data/v1/collections/{col}/items?limit=20&offset=0&order=desc` — 分页查询（支持简单字段等值筛选）
  - `PATCH /data/v1/collections/{col}/items/{id}` — 更新文档
  - `DELETE /data/v1/collections/{col}/items/{id}` — 删除文档

### 4.2 进阶档：PostgreSQL 与 Redis 双协议就近代理（HTTP API + 原生线协议任选）
当应用开启 `enable_postgres: true`（支持创建时开启或通过 `PATCH /apps/{app}` 后期补开）或绑定托管 Redis 数据池时，Hub 自动分配独立 PostgreSQL Schema（`app_<workspace_id>_<app_id>`）与低权限专属角色，并由**托管数据节点 `fndeck-agent` 就近提供两套纯代理接入方式**（底层真实 PG `5432` / Redis `6379` 端口与真实密码永不暴露给应用容器，开发与 AI 可按场景自由选择）：

1. **方式一：免驱动 HTTP 数据代理（Agent `:18081`，无托管 Agent 时平滑回退 Hub）**
   - 容器内直接凭 `FNDECK_DATA_URL` + `Authorization: Bearer $FNDECK_DATA_TOKEN` 调用，无需安装数据库驱动，最适合轻量云函数与 AI 迷你工具：
   - `POST /data/v1/sql` — 执行单条参数化 PostgreSQL SQL（支持 `CREATE TABLE`、`SELECT`、`INSERT/UPDATE/DELETE ... RETURNING` 等；单条查询免外层冗余事务 1-RTT 直跑，纯只读 `SELECT` 自动路由只读从库并支持失败回落主库）：
     - 请求体：`{"sql": "SELECT id, name FROM todos WHERE done = $1 ORDER BY id DESC LIMIT $2", "params": [false, 20]}`
     - 响应体：`{"columns": ["id", "name"], "rows": [{"id": 1, "name": "买菜"}], "rows_affected": 1, "truncated": false}`
   - `POST /data/v1/sql/batch` — 在**同一个 PostgreSQL 事务**内按顺序原子执行多条参数化 SQL（任一条失败整体回滚，适合建表迁移、扣库存/记账等强一致场景）：
     - 请求体：`{"statements": [{"sql": "UPDATE accounts SET balance = balance - $1 WHERE id = $2", "params": [10, 1]}, {"sql": "INSERT INTO logs(msg) VALUES ($1)", "params": ["ok"]}]}`
     - 响应体：`{"results": [{"rows_affected": 1}, {"rows_affected": 1}]}`
   - **安全与限流护栏**：低权限租户角色隔离连接池 + 角色级 `search_path` 绑定；静态拦截 `set_config`、`DO`、`pg_sleep`、`dblink`、`pg_read_file`、`COPY ... PROGRAM` 等越权与 DoS 语句；单条超时默认 `5s`；单次返回行数上限默认 `1000` 行；按 `app_id` 限制在途 SQL 并发度。
2. **方式二：原生 PG / Redis 线协议代理（Agent `:15432` / `:16379`，标准驱动与第三方容器镜像零改造）**
   - 托管数据节点 Agent 同时默认开启 PG v3 协议代理（`:15432`，可通过 `FNDECK_PG_PROXY_ADDR` 定制或设为 `off` 关闭）与 Redis RESP 协议代理（`:16379`，可通过 `FNDECK_REDIS_PROXY_ADDR` 定制或设为 `off` 关闭），发版时自动向容器注入标准连接串与拆散字段（凭据复用 `FNDECK_DATA_TOKEN`，底层真实密码永不进容器）：
     - **PostgreSQL 原生代理（开启独立 PG 且托管节点代理在线时注入）**：
       - `DATABASE_URL`：`postgres://fnd_app_<ws>_<app>:<TOKEN>@<agent_host>:15432/app_<ws>_<app>?sslmode=disable`
       - 拆散变量：`FNDECK_PG_HOST`、`FNDECK_PG_PORT`、`FNDECK_PG_USER`、`FNDECK_PG_PASS`、`FNDECK_PG_DATABASE`、`FNDECK_PG_SCHEMA`
       - 后端连接自动兼容 Trust / Cleartext / MD5 / SCRAM-SHA-256（支持 PG 14~19），完整支持预处理语句、事务、ORM 与第三方开源镜像，与 `/data/v1/sql` 共享同一应用独立 Schema。
     - **Redis 原生代理（托管 Redis 节点代理在线时注入）**：
       - `REDIS_URL`：`redis://:<TOKEN>@<agent_host>:16379/0`
       - 拆散变量：`FNDECK_REDIS_HOST`、`FNDECK_REDIS_PORT`、`FNDECK_REDIS_PASS`、`FNDECK_REDIS_DB`
       - 自动为全部键附加带 Cluster Hash Tag 的租户前缀 `fnd:r:{app:<id>}:`（支持 `SELECT 0..15`、String/Hash/List/Set/ZSet/Bitmap/Stream/Lua/MULTI/PubSub，透明兼容底层单机/哨兵/Cluster），屏蔽 `FLUSHALL`/`CONFIG`/`ACL` 等高危管理命令；键空间与 HTTP `/data/v1/kv`（`fnd:kv:{app:<id>}:`）隔离互不覆盖，且迁移与销毁时自动全量搬迁/清理。
3. **统一快照同步、精准计量与秒级强断连（零 Hub 数据面压力）**
   - Hub 通过 `sync_data_proxy` 按最小权限原则向各托管数据节点 Agent 下发路由快照（SHA-256 判重、零明文令牌传输），并在宿主机防火墙中仅放行受控 Agent 代理端口（严禁放行底层 5432/6379）。
   - Agent 本地对 HTTP、PG 线协议（按 `CommandComplete` 与 `DataRow` 字节）与 Redis 线协议（按读写命令字节）统一精准累计 RU/WU 随心跳增量上报 Hub 记账（发送失败无损回滚防漏计）；欠费、冻结、限额或迁移冻结态下发至 Agent 后，新请求实时拦截且活跃 PG/Redis 代理长连接立即主动断开。

### 4.3 运行期多实例自发现接口
面向游戏大厅、匹配服或有状态服务集群，应用容器在运行期可凭自动注入的 `FNDECK_DATA_URL` 与 `Authorization: Bearer $FNDECK_DATA_TOKEN` 直接查询本应用的跨节点实例分布、实时连接负载与在线边缘网关主机列表：

- `GET /data/v1/endpoints`
- 响应体结构与管理台 `GET /api/v1/workspaces/{ws}/apps/{app}/endpoints` 一致：
  ```json
  {
    "routing_strategy": "consistent_hash",
    "sticky_key": "query:room_id",
    "deployments": [
      {
        "node_uid": "node-xxxx",
        "node_name": "docker-worker-1",
        "ready_replicas": 3,
        "active_conns": 420,
        "draining": false,
        "endpoints": [
          { "instance_id": "r0", "container": "fndeck-app-12-v3-r0", "running": true, "active_conns": 140, "local_port": 41234 }
        ]
      }
    ],
    "gateway_hosts": ["gw1.example.com"]
  }
  ```

---

## 5. 面向 AI 的 MCP 协议契约

Hub 直接暴露标准 MCP 端点（支持 **Streamable HTTP / SSE**，通过 PAT 鉴权；同时 CLI 提供 `fndeckctl mcp stdio` 桥接本地 Stdio 模式）。

### 5.1 13 个核心工具定义

| 工具名 | 必填参数 | 可选参数 | 返回关键字段 |
| :--- | :--- | :--- | :--- |
| `list_workspaces` | 无 | 无 | 当前令牌有权访问的全部工作空间列表（含空间角色与单应用协作空间），以及当前 PAT 是否限定于单个空间的提示 |
| `list_nodes` | 无 | `workspace` | 有权使用的节点池列表、驱动类型、在线节点数、剩余配额 |
| `list_apps` | 无 | `workspace` | 应用摘要列表（`name`, `url`, `status`, `replicas`, `pool`, `postgres_enabled`, `active_plan`）；全局 PAT 省略 `workspace` 或传 `"*"` 时跨全部有权访问的工作空间（含单应用协作）聚合列出 |
| `create_app` | `slug` | `workspace`, `pool_slug`(留空自动选首个在线节点池), `mode`(`code`/`image`, 默认 `code`), `runtime`(`node`/`bun`/`python`, `code` 轨道默认 `node`), `auth_mode`(`public`/`token`, 默认 `public`), `enable_postgres`(默认 `false`) | 新建应用摘要（含公网 `url`、绑定免费套餐 `active_plan`）与可选 `access_token`。**强制绑定平台免费套餐且关闭超额按量（零扣费）**，受用户组免费应用数与节点池权限约束；单应用协作者不能在他人空间新建应用 |
| `prepare_deploy_upload` | `app`, `target`(`code`/`static`/`file`) | `workspace`, `action`(`prepare`/`upload_part`/`complete`, 默认 `prepare`), `upload_id`, `part`(1..256), `data_base64` / `data_text`, `total_parts`, `sha256` | 统一分片上传入口：① `action=prepare`（默认）签发 `upload_id`、HTTP 分片直传 URL 与 512KB 分片上传脚本；② 无终端时可直接在同工具传 `action=upload_part` 逐片上传并传 `action=complete` 合并校验，与 HTTP 分片通道完全互通 |
| `deploy_code` | `app`（`files`、`file_uploads` 与 `upload_id` 至少传一项，支持组合） | `files`, `file_uploads`(`相对路径 -> target=file 的 upload_id`), `upload_id`, `dependencies`(依赖清单), `entry`, `note` | `release_id`, `status`, `url`, `deps_cache_hit`, `build_logs`（数据访问可按需二选一：免驱动 `FNDECK_DATA_URL` HTTP 代理含 `/data/v1/files/multipart` 云存储分片上传，或标准驱动直连 Agent 线协议代理 `DATABASE_URL`/`FNDECK_PG_*` 与 `REDIS_URL`/`FNDECK_REDIS_*`；源码兼容标准 Fetch/WebSocket 与 FastAPI/Flask） |
| `deploy_image` | `app`, `image` | `port`(主端口，默认 `8080`), `port_routes`(可选多端口路径映射数组 `[{"path":"/api","port":8081}]`，仅纯 Docker 节点生效), `command`, `note` | `release_id`, `status`, `url`（自动注入 HTTP 代理与原生 PG/Redis 线协议代理环境变量，第三方开源镜像无需改造即可接入平台内置 PG/Redis） |
| `set_env` | `app`, `vars`(键值对；值为 `null` 表示删除；值中支持 `${FNDECK_PG_HOST}`、`${FNDECK_PG_PASS}`、`${DATABASE_URL}`、`${REDIS_URL}` 等占位符起别名或自定义拼接格式) | `apply`(默认 `true`，保存后自动对已发布应用触发零停机滚动生效，传 `false` 仅写库) | 已生效的键名列表及 `applied`/`apply_message` |
| `query_kv` | `app`, `action`(`list`/`get`/`set`/`delete`) | `key`, `prefix`, `value` | 对应 KV 结果（自动适配 Redis/PG 后端，方便 AI 联调验证） |
| `query_app_sql` | `app`, `sql` | `params`(参数数组), `statements`(多语句事务批处理), `enable_postgres`(未开启时可自动补开) | `columns`, `rows`, `rows_affected`, `truncated`（方便 AI 直接在应用独立 Schema 建表、跑迁移与查库验收） |
| `get_logs` | `app` | `lines`(默认 `100`), `type`(`runtime`/`build`) | 按时间排序的日志文本（已自动脱敏环境变量值） |
| `manage_cron` | `app`, `action`(`list`/`create`/`update`/`delete`/`run`) | `cron_id`, `name`, `schedule`, `timezone`, `http_method`, `target_path`, `payload_json`, `enabled` | 定时任务配置或立即手动触发的状态码、耗时与响应体预览 |
| `deploy_static` | `app`（`files`、`file_uploads` 与 `upload_id` 至少传一项，支持组合） | `files`, `file_uploads`(`相对路径 -> target=file 的 upload_id`), `upload_id`, `patch`(默认 `false`，`true` 时基于现网增量更新), `spa_fallback`(默认 `true`), `note` | 前端静态网页托管版本号、文件总数与总字节数（零容器直出，混合部署时 `/api/*` 与 WebSocket `Upgrade` 握手自动透传后端） |

> 权限与防误操作护栏：
> - **单应用协作者完整可用**：被邀请为单应用 `developer` / `viewer` 协作者的成员，可使用全局 PAT 或限定于该协作空间的 PAT 接入 MCP；调用应用级工具省略 `workspace` 时会自动在全部有权访问的空间（含协作空间）按 `app` 唯一定位（跨空间同名时提示显式指定 `workspace`），且永远无法越权操作同空间其他应用。
> - **计费与高危操作隔离**：MCP `create_app` 仅允许创建免费版应用并关闭超额按量；付费套餐选购/升配、销毁应用、版本回滚、自定义域名绑定与云存储文件管理仍统一收敛到 Web 管理台，降低误操作与意外扣费风险。

### 5.2 AI 典型端到端调用流（“单机秒变联网”闭环）
1. AI 调用 `create_app(slug="score-board", mode="code", runtime="node")` 直接创建免费版应用（或由开发者在 Web 管理台选择付费套餐新建），拿到公网地址 `https://score-board-me.fn.example.com`。
2. AI 调用 `list_apps` 确认目标应用与运行轨道（单应用协作者也可直接发现协作应用）。
3. AI 调用 `deploy_code` 提交 40 行后端接口代码（内部通过 `FNDECK_DATA_URL` 存取排行榜）。
4. AI 直接请求公网地址自测；若接口报错，调用 `get_logs` 拿到报错堆栈 → 修复代码再次 `deploy_code` → 调用 `query_kv` 核验数据落库 → 把可用接口地址嵌入前端单机项目完成交付。
