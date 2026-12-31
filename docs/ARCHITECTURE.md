# fndeck 系统架构总览

> 文档状态：已同步当前生产实现（迁移 `000022`；涵盖 Hub 控数分离、纯边缘零主库单入口网关、托管数据节点 Agent 就近 PG/Redis 数据代理、纯 Docker 跨机 `0 → N` 多实例、零停机逐个滚动更新、万级 WebSocket 长连接零拷贝、粘性一致性哈希、O(1) Lua 原子 KV 与 Token 内存缓存、单条 SQL 1-RTT 直跑优化、节点地域亲和与内网白名单、自定义 OCI 镜像兼容、空间/应用双层协作与 PAT 跨空间操作、CC 全网联防与分级数据池）  
> 目标：为 AI 碎片化开发与中大型实时/游戏服务，提供一套可自托管、支持多用户强隔离、统一纳管 K3s 与纯 Docker 算力池的轻量云函数与弹性服务底座。

---

## 1. 设计目标与核心定位

1. **AI 优先的“单机秒变联网”底座**：让 AI 只需要调用一组极简 MCP（模型上下文协议）或 REST API，即可在几秒内完成“创建应用 → 推送代码 → 自动配好数据存储 → 获得公网 HTTPS 地址 → 拉日志修 Bug”的完整闭环。
2. **异构基础设施统一纳管（双引擎均支持 `0 → N` 多实例弹缩）**：
   - **K3s + Knative Serving 算力池**：基于标准并发指标实现容器级 `0 → N` 自动扩缩容与 Revision 秒级回滚。
   - **纯 Docker / 边缘算力池（无需 K3s）**：通过极薄 Go Agent 接入，支持单机 `0 → N` 自动弹缩 + 零停机滚动更新（旧副本 30s 优雅排空），并在多台 Docker 服务器组成的算力池中由 Hub 按负载水位自动跨机扩缩节点，且无需在设备本地暴露公网端口。
3. **面向大型项目与实时/游戏长连接的单入口高并发数据面**：
   - 全平台收敛至**单一 HTTP/HTTPS/WebSocket 公网入口**（不开放额外裸四层端口池，彻底规避宿主机/网关端口冲突与暴露面风险）；
   - Agent ↔ 边缘网关建立并行多通道 `yamux` 数据池，边缘网关对 WebSocket 采用原生 `Hijack()` 零拷贝直通并拆分独立 5 万+ 长连接并发配额；
   - 支持应用级粘性一致性哈希路由（如按 `query:room_id` / `header:X-Room-ID` 定向分房）与运行期 `/data/v1/endpoints` 实例自发现。
4. **代码与底层解耦**：同一份热加载业务代码不绑定单机环境，可在纯 Docker 节点池与 K3s 弹性池之间平滑一键迁移。
5. **多用户与安全隔离**：原生支持多用户注册、工作空间隔离、空间级 + 应用级双层协作者 RBAC（基于角色的访问控制）、PAT 全空间/单空间动态作用域、节点池权限边界、边缘 WAF/CC 全网联防与 Docker 双链主机防火墙，避免租户越权或失控代码拖垮宿主机。

---

## 2. 总体拓扑与数据流

<p align="center">
  <img src="../assets/architecture.svg" alt="fndeck 系统总体架构图" width="100%" />
</p>

```text
                公网用户 / 前端应用 / 实时客户端(HTTP · HTTPS · WebSocket)
                               │
                 ┌─────────────▼─────────────┐
                 │ 前置反代/LB (Nginx/Caddy) │  (可选，亦支持网关原生 SNI HTTPS 单入口直出)
                 └─────────────┬─────────────┘
                               │ 单一七层泛域名 / 自定义域名入口 (HTTP / HTTPS / WSS)
                 ┌─────────────▼─────────────┐
                 │  纯边缘入口网关 1..N 台     │  (fndeck-gateway，零主库/零 Redis)
                 │ • 全内存路由/SNI/静态 LRU  │  • WS Hijack 零拷贝 + 独立 5 万长连接配额
                 │ • 粘性一致性哈希(分房路由)  │  • 多实例实例级精准路由与同区亲和调度
                 │ • WAF/CC 清洗与全网联防    │  • 日志优先级队列削峰 & 预聚合上报
                 └──────┬─────────────┬──────┘
         WSS+yamux 控制面│             │ Agent 多通道并行 yamux 数据隧道池
         (快照/联防/上报)│             │ (Hub 自动下发调度，按需懒扩与空闲回收)
        ┌───────────────▼───────┐     │
        │     fndeck Hub 总控    │     │   (GoFrame v2 + PG + Redis)
        │ • FNDECK_ROLE=all|ctrl│     │   • 单一总控，支持控数分离与多副本水平扩容
        │ • REST / MCP / Web台   │     │   • 跨节点自动扩缩巡检 & sync_gateways 调度
        │ • /data/v1/* & endpoints│    │   • 网关容器编排自上报/自动发现地址
        └───────┬───────────────┘     │
                │ 单 Hub 控制长连接    │
                ├─────────────────────┴──────────────┐
         ┌──────▼──────┐                      ┌──────▼──────────┐
         │  Agent      │                      │  Agent          │
         │ (Docker驱动)│                      │ (K3s-Knative驱动)│
         │ 纯Docker集群│                      │ Linux K3s 集群  │
         │ 0→N 自动弹缩│                      │ 0→N 弹性扩容    │
         │ 零停机+防火墙│                      │ NetworkPolicy   │
         └──────┬──────┘                      └──────┬──────────┘
                │                                    │
         ┌──────▼────────────────────────────────────▼──────┐
         │               统一运行载体（三轨）                 │
         │ • 热加载通用镜像(Node/Bun/Py) • 自定义镜像 • 静态 │
         └──────────────────────────────────────────────────┘
```

### 2.1 设备纳管红线
- **K3s 与 Docker 并存的 Linux 主机**：只以 `k3s-knative` 类型接入，禁止同时再注册为纯 Docker 节点，防止内存超卖与端口冲突。
- **NAS / 存量纯 Docker 设备**：只部署轻量 Agent 容器（挂载本地 Docker Socket），不魔改宿主机内核，不暴露公网 Docker 端口；可设为平台超管私有节点池，不向普通注册用户开放。

---

## 3. 核心能力边界（当前生产能力 vs 明确不做）

### 当前生产已落地能力
- **三轨运行形态**：
  1. **代码热加载轨道**：预置 `Node`、`Bun`、`Python` 通用运行时镜像；预装高频依赖并按依赖清单哈希缓存装包，业务代码变更 1～2 秒生效。
  2. **自定义镜像轨道**：支持部署任意 OCI 容器镜像（受权限与配额管控，用于重依赖或游戏服/C++/Go/Rust 编译产物）。
  3. **零容器前端静态托管轨道**：直接由边缘网关内存 LRU 缓存 + S3/本地制品直出，支持 SPA 回退与同域 `/api/*` + WebSocket 融合反代。
- **双底层弹性驱动（均支持 `0 → N` 多实例）**：
  - `docker` 驱动：支持单机 `0 → N` 并发自动弹缩、零停机滚动更新（30s 长连接优雅排空）、多台纯 Docker 服务器自动跨机扩缩节点及双链宿主防火墙隔离。
  - `k3s-knative` 驱动：基于 Knative Serving 实现 `0 → N` 并发弹缩与 Revision 秒级灰度/回滚。
- **单入口高并发七层流量与粘性路由**：
  - 全平台统一走 HTTP / HTTPS / WebSocket 单一入口（不额外暴露裸四层端口，减少端口冲突与安全暴露面）；
  - WebSocket 原生 `Hijack()` 零拷贝转发 + 多通道并行 `yamux` 隧道池 + 独立 5 万+ 长连接配额；
  - 应用级 `least_conn` / `round_robin` / `consistent_hash`（Jump Consistent Hash 粘性分房路由）与运行期 `/data/v1/endpoints` 自发现。
- **分级内置数据层与数据节点 Agent 就近代理**：
  1. **KV 存储**：优先对接 Redis / Valkey（支持单机/哨兵/Cluster 分片，4 段 O(1) Lua 原子脚本），未配置自动降级回 PG `app_kv`。
  2. **独立 PG Schema 与 Redis 双协议代理**：同时提供免驱动 HTTP 代理（`/data/v1/sql` 单条 1-RTT 直跑 + 读写分离、`/data/v1/sql/batch` 原子事务与 `/data/v1/kv/*`）以及原生线协议代理（`DATABASE_URL` + `FNDECK_PG_*`、`REDIS_URL` + `FNDECK_REDIS_*`，兼容任意标准驱动、ORM 与第三方开源容器镜像），容器永不接触底层真实数据库端口与密码，支持独立 PG/Redis 数据池纳管与跨算力池一键全量迁移。
  3. **数据节点 Agent 就近三协议代理**：托管 PG / Redis 所在节点的 `fndeck-agent` 默认开启 HTTP（`:18081`）、PG v3（`:15432`）与 Redis RESP（`:16379`）三协议就近代理，由 Hub 下发最小权限路由快照并随心跳精确回收 RU/WU 增量，欠费/冻结/迁移时秒级拦截并主动踢断活跃长连接，彻底卸载 Hub 数据面压力（外部无 Agent 数据库 HTTP 接口平滑回退 Hub）。
  4. **云存储与对象存储**：内置 `/data/v1/files` 应用云存储，代码包与静态产物支持对接任意 S3 兼容对象存储（如 MinIO / RustFS）或本地卷。
- **完整治理、计费与多入口**：
  - 多用户 + 空间/应用双层协作者 RBAC（支持按昵称/用户名/邮箱搜索选人）+ 用户组配额 + 支持跨空间动态调整作用域的 PAT + OIDC 单点登录、自定义域名（含原生 SNI HTTPS 证书热加载）、分布式防重 Cron、按量计费/应用包月套餐、主动 Webhook 告警与审计日志。
  - 四类交互入口：REST API、MCP 服务端（13 个核心工具，全量上传支持分片，供 AI 直连并支持 `list_workspaces` 跨空间发现）、`fndeckctl` CLI、Vue 3 全屏管理控制台。

### 明确不做（坚持成熟中间件优先与边界克制）
- 不内置 ACME 自动签发泛域名证书（泛域名证书签发交由前置 Nginx/Caddy/Traefik 或标准证书工具处理，网关专注 SNI 热加载）。
- 不做重型在线 Web IDE（AI 写码与编辑走本地/MCP 闭环，Web 控制台聚焦部署管理、监控、日志与配置）。
- 不内置云端 Docker 镜像构建集群（`docker build` 由外部 CI/CD 或开发者完成，热加载轨道已覆盖常规快速发版）。
- 不自研时序监控存储、对象存储或分布式消息队列内核（统一对接标准 OTLP 可观测后端、S3 兼容存储与 Redis/Valkey）。

---

## 4. 技术栈选型与工程规范

### 4.1 技术栈总览

| 模块 | 技术选型 | 选型理由 |
| :--- | :--- | :--- |
| **Hub 中心控制面** | **Go + GoFrame v2（`gf`）** | 严格遵守 GoFrame 脚手架与分层规范，支持 `FNDECK_ROLE=all|control` 控数分离，统一承担控制面、数据层、计费与边缘调度 |
| **纯边缘入口网关** | Go（`fndeck-gateway`，零 PG / 零 Redis） | 仅凭 Hub 地址与令牌启动，容器编排配 `FNDECK_PUBLIC_URL` 自动上报（未配自动探测本机 IP+端口），纯内存热路径路由、SNI 证书与 WAF/CC 联防 |
| **Agent 节点代理** | Go（Docker Official SDK / Kubernetes `client-go`） | 轻量单二进制，仅需配置单个 Hub 地址即可自动并行挂载多台边缘网关隧道，支持 `linux/amd64` 与 `linux/arm64` |
| **长连接数据隧道** | 多通道并行 `WSS + yamux` | 全部业务流量统一收敛至七层 HTTP/HTTPS/WebSocket 单入口，经多通道并行 `yamux`（默认上限 4 条、按需懒扩）打散消除单 TCP 队头阻塞；WebSocket 走原生 `Hijack()` 零拷贝直通 |
| **主数据库与内置数据层** | **PostgreSQL（主库/SQL/集合）+ Redis（可选/推荐 KV 与分布式协调）** + `golang-migrate` 迁移 | PG 承载 Hub 元数据、轻量集合与应用独立 Schema；KV 抽象可插拔驱动，接入 Redis（兼容 Valkey / Redis Cluster）卸载高并发缓存压力并支持横向扩容，未配置 Redis 时自动降级回 PG |
| **K3s 弹性引擎** | K3s + Knative Serving + Kourier（轻量网关） | CNCF 成熟方案，提供标准并发驱动的 `0 → N` 扩缩容与请求队列唤醒 |
| **前端控制台** | **Vue 3（`<script setup>` + TypeScript + Vite）** | 全屏 Web 管理台，覆盖实时仪表盘、节点与边缘网关调度、多实例管理、数据池运维、日志观测与账单治理 |

### 4.2 GoFrame v2 脚手架开发规范
1. **标准脚手架初始化**：后端工程使用 GoFrame CLI（`gf init`）初始化，严格遵循 GoFrame v2 标准目录分层与工具链（`gf gen dao`、`gf gen ctrl`、`gf build`）。
2. **职责分层边界**：
   - `api/*/v1/`：维护请求/响应结构体契约（`g.Meta` 路由元信息与 `v:` 参数校验规则）。
   - `internal/controller/`：薄控制器层，仅负责接收校验参数、调用 Service 并组装响应。
   - `internal/service/`：核心业务实现层（直接承接业务逻辑，不额外堆叠冗余转发层）。
   - `internal/dao/`、`internal/model/do/`、`internal/model/entity/`：全部由 `gf gen dao` 根据数据库结构自动生成，**严禁手工修改生成文件**。
3. **ORM 与错误处理红线**：
   - 数据库写入与条件查询统一使用生成的 `DO` 结构体（`internal/model/do/`），禁止拼接 `g.Map` 透传不可控字段。
   - 核心业务表统一配置 `created_at`、`updated_at`、`deleted_at` 字段，充分利用 GoFrame 自动时间维护与软删除机制（不手工写入时间字段，不手写 `deleted_at IS NULL`）。
   - 错误处理统一使用 `gerror`，保留完整错误码与堆栈上下文。

### 4.3 PostgreSQL 主数据库与版本迁移规范
1. **优先使用 PostgreSQL**：Hub 主数据库通过 GoFrame PostgreSQL 驱动接入，支持元数据、内置轻量数据表与进阶租户 Schema 的统一运维。
2. **版本化迁移机制**：
   - 全部表结构变更必须通过 `manifest/migrations/` 下的成对迁移脚本管理（如 `000001_init_schema.up.sql` 与 `000001_init_schema.down.sql`），使用 `golang-migrate` 执行升级、回滚与版本核验。
   - 提供独立的迁移命令入口（例如 `cmd/migrate`，支持 `up`、`down`、`version`），启动或发版升级前可自动或显式执行迁移。
   - 所有表和核心业务字段必须在 SQL 迁移中写明中文 `COMMENT ON TABLE / COLUMN` 备注；每次表结构变更遵循固定顺序：**新增迁移 SQL → 对目标 PostgreSQL 执行迁移 → 运行 `gf gen dao` 同步代码**。
3. **凭据与配置隔离**：`manifest/config/config.yaml` 仅保存非敏感基础配置，数据库连接串、加密主密钥等凭据一律通过环境变量或部署 `.env` 注入，严禁写入仓库或镜像。

### 4.4 内置数据层分中间件架构与全链路扩容边界

为了让迷你应用既能零门槛开发、又能在并发扩容时不互相拖垮，数据层按访问特征拆分中间件并统一抽象接口：

| 数据能力 | 推荐承载中间件 | 扩容方式与当前边界 |
| :--- | :--- | :--- |
| **KV（高频键值 / 缓存）** | **Redis / Valkey**（配置 `FNDECK_REDIS_URL` 启用；未配置时自动降级回 PG `app_kv`） | 支持单机 → 主从哨兵 → **Redis Cluster 分片横向扩容**。Key 统一带 Hash Tag：`fnd:kv:{app:<app_id>}:<key>`，确保同应用数据落入同一槽位且不跨片报错；前缀列举采用增量 `SCAN`（禁止 `KEYS *`）；写入层限制单值体积（默认 256KB）与单应用键数配额。 |
| **Collections（轻量文档）** | **PostgreSQL JSONB**（`app_collection_items`） | 随 PG 升级或读写分离扩展，适合免建表的轻量记录。 |
| **云关系数据库（SQL）** | **PostgreSQL 独立 Schema + `/data/v1/sql` HTTP 代理（及付费套餐 `DATABASE_URL` 直连）** | **函数计算层可 0→N 自由扩容**而不打爆 PG 连接数：HTTP 代理采用专属低权限租户角色连接池 + 事务级 `search_path` / 超时保护；免费版默认关闭 `DATABASE_URL` 直连（仅走 HTTP SQL 代理），付费套餐或超管开启 `allow_pg_direct` 的套餐支持容器直连并由 Hub 按分钟采样 `pg_stat_user_tables` 增量计入 RU/WU（扣除 HTTP SQL 抵扣量防双算），欠费/冻结/超限时自动 `ALTER ROLE NOLOGIN` 踢断直连并在恢复后自动解锁。 |
| **大文件 / 代码包（三期按需）** | **S3 兼容对象存储**（如自托管 MinIO / RustFS 或任意兼容 S3 协议的对象存储） | 独立水平扩容，同时可替代 Hub 本地卷存放热加载代码包，为 Hub 多副本解除磁盘单点。 |

**平台全链路自动扩容边界（如实对齐）：**
- **双引擎均已支持 `0 → N` 自动多实例弹缩**：
  - **K3s 节点池**：基于 Knative Serving 按并发自动弹缩；
  - **纯 Docker 节点池（已升级）**：解除单实例限制，支持**单机按并发阈值自动拉起/回收多容器 + 零停机滚动发版（旧副本优雅排空）**，并在多机纯 Docker 池中由 Hub 巡检按负载水位（扩容 15s 防抖、缩容 5min 防抖）**自动跨机扩缩节点**。
- **单入口高并发长连接与粘性路由（已落地）**：
  - 全平台统一采用 HTTP / HTTPS / WebSocket 单入口（已移除高风险的裸四层端口池暴露，避免端口冲突与非预期公网暴露）；
  - 边缘网关 WebSocket 走原生 `Hijack()` 零拷贝直通、普通 HTTP 复用共享 `Transport` 与缓冲池，HTTP 与长连接使用独立并发配额（单网关默认支持 5 万长连接）；
  - Agent ↔ 边缘网关默认维护多条并行 `yamux` 数据通道消除单 TCP 队头阻塞；
  - 应用级支持 `least_conn` / `round_robin` / `consistent_hash`（按 `query:room_id` / `header:X-Room-ID` / `client_ip` 实现跨机与同机多副本实例级 Jump Consistent Hash，支持 `X-Fndeck-Instance` 定向与 `min_scale == max_scale` 锁定固定副本防脑裂），单实例并发上限放开至 `50000`，容器显式注入 `FNDECK_NODE_UID` / `FNDECK_INSTANCE_ID`、配置 `nofile=65535` 与可配排空宽限期 + `/__drain` 提前通知，并支持边缘网关与算力节点按 `region` 同区亲和调度及可信代理/标准 CDN 源 IP 头防伪造提取。
- **Hub 多副本水平扩容、全链路多 IP 池择优与一次性令牌入群（已落地）**：多副本部署时通过共享 Redis 承担 **Agent/边缘网关归属路由、分布式 Lua QPS 限流、分布式任务/结算防重锁、网关 60 分钟流量指标全局聚合、以及 Pub/Sub 热配置与缓存失效跨副本广播**，配合共享 S3 兼容对象存储存放代码包、云存储文件与静态站点产物，彻底消除控制面与网关进程内单点状态。Hub、边缘网关与 Agent 统一自动采集本机有效网卡 IP（物理局域网 + 虚拟组网，剔除容器网桥）并由 Hub 汇总下发多 IP 候选池，客户端经公共 `netpool` 并发竞速择优（同局域网优先、跨网走虚拟组网、异网兜底公网）并在断线或排空时 300ms 内快速故障转移接力；新 Hub 副本支持仅配任意 1 个在线 Hub 地址与 10 分钟一次性加入令牌自动拉取集群配置并本地持久化，告别手抄多环境变量。
- **Hub 中枢总控 + 纯边缘零主库 Gateway 架构（已落地）**：
  - **Hub 角色隔离（`FNDECK_ROLE=all | control`）**：单机或小规模默认 `all`（兼容既有部署）；大规模可切为 `control` 中枢模式，Hub 关闭泛域名公网业务流量，仅暴露带鉴权的控制面入口（控制台、API、MCP、`/agent/connect`、`/gateway/connect`、`/data/v1/*`），确保单台低配总控不被公网业务洪峰或泛域名攻击拖垮。
  - **零主库纯边缘入口（`fndeck-gateway`）**：公网可水平部署 1～N 台独立边缘网关，启动仅需 `Hub 地址 + 网关凭据`，**不直连 PostgreSQL 与 Redis**；通过加密长连接接收 Hub 下发的全量/增量内存路由快照、SNI 证书、静态索引与安全策略，热路径 100% 纯内存查表，并支持排空维护（`/health` 自动返回 `503` 供外层负载均衡/CDN 自动摘流）。
  - **Hub 自动调度与 Agent 多隧道直连**：所有算力节点 Agent 始终只配置 **1 个 Hub 地址**；边缘网关上线、权重调整或进入排空维护时，Hub 自动通过 `sync_gateways` 下发分配清单，Agent 自动并发建立/摘除对应边缘网关的加密数据隧道。
  - **CC 清洗全网联防、排队削峰与内部低流量治理**：任一边缘网关清洗封禁恶意 IP 后去重排队上报 Hub，Hub 防抖合批秒级广播给**全部在线边缘网关与全部在线 Agent** 实现全网联防；访问日志通过有界优先级队列（优先保留 4xx/5xx 异常、10s 攒批或满 250 条立即唤醒、失败退避）上报，分钟级统计与计费增量每 20s 预聚合批量上报；路由快照采用内容 `SHA-256` 判重（`120s` 兜底巡检无变化 0 字节跳过），全链路控制面大于 `1KB` 的载荷自动走 `0x03` 定长 gzip 压缩，配合 `20s` 差量心跳、`30s` 隧道保活与并行通道按需懒扩（空闲收缩至 1 条），避免内部服务通信消耗多余带宽。

### 4.5 统一单编排分级部署方案（一个 Compose 一键启停）

尽管引入了 Redis 等中间件，但**部署不增加心智负担**——全部基础服务收口在**同一份 `docker-compose.yaml`** 中管理，按需通过环境变量与 Compose `profiles` 分级启用：

| 部署档位 | 启动命令 | 包含容器 | 适用场景与说明 |
| :--- | :--- | :--- | :--- |
| **标准默认档（推荐）** | `docker compose up -d` | `hub` + `postgres` + `redis` | **一条命令全部拉起**，仅 3 个轻量容器（合计约 300MB 内存），共享内网、自动健康检查，开箱即享完整 Redis KV + PG 独立关系库 + `/data/v1/sql`。 |
| **极简降级档** | 去掉 `redis` 且留空 `FNDECK_REDIS_URL` | `hub` + `postgres` | 极低配机器仅需 2 个容器，KV 自动透明降级回 PG `app_kv`，无需改任何代码。 |
| **扩展对象存储档（可选）** | `docker compose --profile s3 up -d` | `hub` + `postgres` + `redis` + `minio/rustfs` | 需要本地自托管 S3 存储代码包或文件时按需开启；若直接使用外部 S3 兼容对象存储，只填 `.env` 环境变量，**无需多起容器**。 |
| **扩展纯边缘网关档（可选）** | `docker compose --profile gateway up -d` 或独立服务器运行 `fndeck-gateway` | 仅 `gateway`（零主库依赖） | 配合 `FNDECK_ROLE=control` 实现控数分离；仅需配置 `FNDECK_HUB_WS_URL`、令牌与 `FNDECK_PUBLIC_URL`，连上 Hub 后自动上报并调度全网 Agent 建连。 |
| **外接托管/集群档** | 修改 `.env` 连接串 | 仅 `hub`（可多副本） | 将 `FNDECK_DB_DSN` / `FNDECK_REDIS_URL` 指向外部高可用 PostgreSQL 集群与 Redis Cluster，编排与业务代码零改动平滑扩容。 |

### 4.6 双 Hub + 多边缘网关零停机平滑滚动升级与 Nginx 前置参考

当生产环境部署 **≥ 2 台 Hub + ≥ 2 台边缘网关 + ≥ 2 台同池算力节点** 时，可实现端到端平滑升级流水线：

1. **阶段一：双 Hub 顺序升级（前置 Nginx 零报错摘流）**
   - 每台 Hub 可在 `network_mode: host` 下自动采集物理局域网与虚拟组网 IP 池（或显式配置 `FNDECK_HUB_PEER_URL`，支持逗号分隔多地址），新 Hub 可凭 `FNDECK_BOOTSTRAP_HUB` + 10 分钟一次性加入令牌自动接入共享 Redis / PostgreSQL；
   - Hub 收到 `SIGTERM` 停机信号时自动将 `/health` 置为 `503`（`status: "draining"`）并维持 `FNDECK_HUB_SHUTDOWN_DRAIN_SEC`（默认 5 秒）供前置反代摘流与在途请求排空；
   - 外层部署先升级 `hub-1` 至 `/health` 返回 `200`，再升级 `hub-2` 至 `/health` 返回 `200`。
2. **阶段二：多 Hub 版本共识门禁 + 重连即检版本**
   - 各 Hub 持续向 Redis 登记集群成员（5 分钟 TTL）与实时版本心跳（25 秒 TTL）；
   - 仅当**全部 Hub 副本均在线、非排空、且版本与 commit 完全一致并稳定保持 20 秒**时，才放行下游自动滚动升级；
   - 旧版 Gateway / Agent 重连上报版本不符后，通过 15 秒防抖窗口自动聚合成同一批队列，无需干等定时巡检周期。
3. **阶段三：严格串行滚动（先边缘网关 → 后算力节点，含 60 秒长连接排空）**
   - **边缘网关逐台滚动**（支持跨 Hub 副本控制转发）：先下发 `draining=true`（`/health` 变 `503`）→ 等待前置反代摘流缓冲（默认 10 秒）→ 等待活跃长连接 `active_long_conns` 自然归零（默认上限 60 秒）→ 容器替换重连确认健康 → 自动解除 `draining`；
   - **算力节点逐台滚动**：自动标记 `draining` → 同池健康节点预热就绪并原子切流（同步推送网关快照）→ 等待源节点旧容器活跃长连接自然归零（默认上限 60 秒）→ 清理旧容器并重建 Agent → 重连确认健康后自动解除 `draining`；
   - 可在控制台「节点与资源池 → 自动更新策略」中配置可选维护时间窗（如 `03:00-06:00`）与「单副本组件有活跃长连接时延后自动更新」。

**Nginx 前置参考配置（双 Hub + 双边缘网关）：**

```nginx
upstream fndeck_hub {
    server 10.0.0.11:18000 max_fails=2 fail_timeout=10s;
    server 10.0.0.12:18000 max_fails=2 fail_timeout=10s;
    keepalive 64;
}

upstream fndeck_gateway {
    server 10.0.0.11:18080 max_fails=2 fail_timeout=10s;
    server 10.0.0.12:18080 max_fails=2 fail_timeout=10s;
    keepalive 128;
}

# 1. 控制面与隧道入口（fn.example.com）
server {
    listen 443 ssl http2;
    server_name fn.example.com;

    location / {
        proxy_pass http://fndeck_hub;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 3600s;
        # Hub 排空返回 503 或重启瞬间自动无感切到另一台健康 Hub
        proxy_next_upstream error timeout http_502 http_503 http_504;
    }
}

# 2. 业务泛域名入口（*.fn.example.com，指向多活边缘网关）
server {
    listen 443 ssl http2;
    server_name *.fn.example.com;

    location / {
        proxy_pass http://fndeck_gateway;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 3600s;
        proxy_next_upstream error timeout http_502 http_503 http_504;
    }
}
```

> 提示：若前置反向代理支持主动健康检查（如带 `nginx_upstream_check_module` 的 Nginx / OpenResty、Caddy 或 HAProxy），建议每 2 秒探测 `/health`（连续 2 次非 200 即摘除），配合网关 `gateway_pre_drain_sec=10s` 与 `long_conn_drain_timeout_sec=60s` 可实现更快的零报错摘流。

---

## 5. 多用户、工作空间与 RBAC 权限模型

### 5.1 核心实体关系
- **User（用户）**：支持注册/登录，拥有系统级身份（`super_admin` 平台超管 / `user` 普通用户）。
- **Workspace（工作空间/项目组）**：资源与权限/配额隔离的最小边界；每位用户注册后默认拥有一个个人空间，也可邀请成员协作。计费结算统一归集至空间所有者个人账号（`owner_user_id`，详见 [计费与商业化设计](BILLING.md)）。
- **NodePool（节点池）**：由平台超管划分（例如 `public-k3s` 公共弹性池、`private-docker` 私有 Docker 池），并绑定可见范围（公开 / 指定空间白名单）。
- **App（迷你应用）**：归属于唯一 Workspace，绑定目标 NodePool、运行轨道、代码/镜像版本、环境变量与数据存储配置。
- **PAT（个人访问令牌）**：用户签发给 AI 客户端（MCP）或 CLI 使用的令牌，可精确限定作用空间、过期时间与权限集（如仅部署、只读日志、禁止删除）。

### 5.2 角色权限矩阵

| 角色 | 作用范围 | 核心权限 |
| :--- | :--- | :--- |
| `super_admin` | 全局平台 | 管理所有节点与节点池、调整全局/空间配额、启停注册、开关自定义镜像权限、查看全局审计 |
| `workspace_owner` | 所属空间 | 管理空间成员与角色、创建/删除应用、管理加密环境变量、签发空间级 PAT |
| `developer` | 所属空间 | 创建/部署/回滚应用、查看日志、读写应用内置 KV 与 PG Schema、签发受限开发 PAT |
| `viewer` | 所属空间 | 只读查看应用列表、状态与脱敏日志（不可见加密环境变量明文） |

---

## 6. 安全边界与资源护栏（多用户环境必守）

1. **泛域名隔离策略**：
   - 应用默认分配 `<app-slug>.<workspace-slug>.fn.<domain>`（或经校验全局唯一的自定义短名），天然防止不同用户应用重名冲突，并隔离浏览器 Cookie/LocalStorage 作用域。
2. **强制资源硬上限**：
   - 每个应用均受空间配额与单容器上限约束（默认例：`CPU 0.5 核 / 内存 256MB / 单请求超时 30s / 并发上限 / 临时磁盘上限`），超出自动限流或由内核 OOM 终止，禁止拖垮宿主机。
3. **节点与镜像权限隔离**：
   - 普通用户禁止挂载宿主机路径、禁止开启特权容器（`privileged`）、禁止绑定宿主机网络（`hostNetwork`）。
   - 自定义镜像轨道默认仅允许管理员或指定白名单镜像仓库，防止恶意容器提权。
4. **网关防火墙与全网联防**：
   - 入口层内置轻量 WAF 与 CC 清洗引擎（阻断高危探测路径、SQLi/XSS/路径穿越/命令注入/可疑扫描器特征、隧道认证防爆破、全局/单 IP 并发连接上限及防 Slowloris 请求头超时）。
   - 任一边缘网关触发恶意 IP 封禁后自动去重上报 Hub，Hub 防抖合批广播至全部在线边缘网关与全部在线 Agent 实现秒级全网联防。
5. **跨应用租户隔离与内网防火墙（防横向穿透与 SSRF）**：
   - **HTTP 响应清洗与信任头剥离**：网关入口强制剥离外部伪造的内部代理头，出口自动剥离租户返回的父域名 `Set-Cookie`（防跨子域 Cookie 投毒）、`X-Accel-Redirect` / `X-Sendfile` 等内部反代指令头，并将租户 `Cache-Control: public` 收紧为 `private` 且附加 `Vary: Host`。
   - **Docker 双链主机与出站隔离**：Agent 为租户创建隔离 Bridge 网络并自动注入 `iptables` 规则（自动适配 `nft` / `legacy` 后端及 `DOCKER-USER` / `FORWARD` 兜底）：`FNDECK-APP-EGRESS` 阻断容器访问私有网段、Metadata 及其他租户容器，`FNDECK-APP-INPUT` 阻断容器访问宿主机自身全部非显式放行端口（需为 Agent 授予最小化 `cap_add: [NET_ADMIN]`，严禁使用 `privileged`）。
   - **SQL 代理防逃逸与装包防注入**：`/data/v1/sql` 事务内强制 `SET LOCAL ROLE` + `SET LOCAL search_path` + 超时保护，并静态拦截 `set_config`、`DO`、`pg_sleep`、`dblink`、`pg_read_file` 等越权/DoS 原语；依赖安装严格校验依赖清单并禁用危险生命周期脚本与本地路径/命令行参数注入。
6. **凭据与密钥保护**：
   - 应用环境变量（如大模型 API Key）在 Hub 数据库中采用对称加密（AES-256-GCM）落盘，接口与日志永不回显明文。
   - 节点注册使用一次性签发令牌交换独立节点凭据（首次连接后即焚密文）；边缘网关跨机兜底转发使用独立派生的短期 HMAC 签名密钥校验，支持单节点/单网关随时吊销。

---

## 7. 当前代码目录结构（GoFrame v2 + Vue 3 分层规范）

遵循“按职责拆成短小、独立模块，严格对齐 GoFrame v2 脚手架”的原则：

```text
fndeck/
├── server/                          # 后端（标准 GoFrame v2 脚手架工程）
│   ├── main.go                      # Hub 主程序入口
│   ├── api/                         # 接口契约定义（v1 手写契约，接口文件由 gf gen ctrl 生成）
│   ├── cmd/
│   │   ├── migrate/                 # PostgreSQL 主数据库版本迁移命令入口
│   │   ├── agent/                   # 节点 Agent 轻量二进制入口（Docker / K3s 双驱动）
│   │   ├── gateway/                 # 纯边缘零主库入口网关二进制入口（fndeck-gateway）
│   │   └── cli/                     # 开发者命令行工具 fndeckctl 入口
│   ├── hack/                        # GoFrame CLI 代码生成配置（config.yaml）
│   ├── internal/
│   │   ├── cmd/                     # Hub 启动命令、路由注册与中间件装配
│   │   ├── consts/                  # 全局常量与错误码定义
│   │   ├── controller/              # 薄控制器层（由 gf gen ctrl 生成骨架）
│   │   ├── service/                 # 核心业务层（auth/app/appdata/gatewaymgr/secguard/telemetry 等按域拆分）
│   │   ├── dao/                     # 数据访问层（由 gf gen dao 生成，严禁手改）
│   │   ├── model/
│   │   │   ├── do/                  # 数据操作对象（由 gf gen dao 生成，严禁手改）
│   │   │   └── entity/              # 数据表实体模型（由 gf gen dao 生成，严禁手改）
│   │   ├── gateway/                 # Hub 内置泛域名网关、响应安全清洗、限流与隧道转发
│   │   ├── edgegateway/             # 纯边缘零主库网关引擎（内存快照、balancer 粘性哈希、ws_hijack 零拷贝、自上报发现、排队上报）
│   │   ├── tunnel/                  # Hub ↔ Agent / Gateway 加密长连接、多通道 yamux 连接池与自动调度
│   │   ├── hostmetrics/             # 宿主机 CPU/内存/磁盘/网络与可达 IP 探测公共模块
│   │   └── driver/                  # Agent 侧统一驱动接口与 docker（replicas 多实例弹缩、双链防火墙与装包守卫）/ knative 双实现
│   └── manifest/
│       ├── config/                  # 基础配置模板（不含敏感凭据）
│       ├── migrations/              # PostgreSQL 版本化迁移脚本（*.up.sql / *.down.sql）
│       └── docker/                  # Hub / Agent / Gateway 容器构建与编排清单
├── web/                             # Vue 3 前端管理台工程（TypeScript + Vite）
│   ├── src/                         # 组件、视图、API 封装、工具与状态管理
│   └── package.json
├── runtimes/
│   ├── node/                        # 通用 Node 热加载运行时镜像与入口脚本
│   ├── bun/                         # 通用 Bun 热加载运行时镜像与入口脚本
│   └── python/                      # 通用 Python 热加载运行时镜像与入口脚本
└── docs/                            # 架构、协议、数据库、API/MCP 与实施路线文档
```
