# fndeck 系统架构总览

> 文档状态：一期（M1~M3）已实现并验收，二期（M4 数据层与扩容增强）设计定稿待确认  
> 目标：为 AI 碎片化开发的迷你项目与小工具，提供一套可自托管、支持多用户隔离、统一纳管 K3s 与纯 Docker 设备的轻量云函数与弹性服务底座。

---

## 1. 设计目标与核心定位

1. **AI 优先的“单机秒变联网”底座**：让 AI 只需要调用一组极简 MCP（模型上下文协议）或 REST API，即可在几秒内完成“创建应用 → 推送代码 → 自动配好数据存储 → 获得公网 HTTPS 地址 → 拉日志修 Bug”的完整闭环。
2. **异构基础设施统一纳管**：
   - 未来主力与高弹性场景：依托 **K3s + Knative Serving** 实现真正的 `0 → N` 并发自动扩缩容。
   - 存量纯 Docker 与受限设备（如 NAS 或边缘单机）：通过极薄 Go Agent 接入，支持 `0 ↔ 1` 按需唤醒/空闲休眠及常驻模式，且无需在设备本地暴露公网端口。
3. **代码与底层解耦**：同一份热加载业务代码不绑定单机环境，可在纯 Docker 节点与 K3s 弹性池之间平滑迁移。
4. **多用户与安全隔离**：原生支持多用户注册、工作空间隔离、RBAC（基于角色的访问控制）与节点池权限边界，避免租户越权或失控代码拖垮宿主机。

---

## 2. 总体拓扑与数据流

```text
                公网用户 / 迷你项目前端 / AI 客户端
                               │
                 ┌─────────────▼─────────────┐
                 │  前置反向代理 (Nginx/Caddy) │
                 │  • 泛域名 TLS 证书终止     │
                 │  • *.fn.<domain> 转发      │
                 └─────────────┬─────────────┘
                               │ 纯 HTTP + WebSocket
                 ┌─────────────▼─────────────┐
                 │        fndeck Hub         │  (GoFrame v2 服务端)
                 │  • 多用户 / RBAC / PAT鉴权 │
                 │  • 泛域名流量网关与限流    │
                 │  • REST API / MCP / CLI   │
                 │  • 内置轻量数据 API (KV/表)│
                 │  • PG 主库迁移 & Schema管理│
                 │  • Vue 3 极简只读状态页    │
                 └──────┬─────────────┬──────┘
         TLS 加密长连接  │             │  TLS 加密长连接
       (控制信令+流量隧道)│             │ (控制信令+流量隧道)
                 ┌──────▼──────┐ ┌────▼────────────┐
                 │  Agent      │ │  Agent          │
                 │ (Docker驱动)│ │ (K3s-Knative驱动)│
                 │ NAS/纯Docker│ │ Linux K3s 集群  │
                 │ 0↔1 唤醒休眠│ │ 0→N 弹性扩容    │
                 └──────┬──────┘ └────┬────────────┘
                        │             │
                 ┌──────▼─────────────▼──────┐
                 │     统一运行载体（双轨）    │
                 │ • 热加载通用镜像(Node/Py)  │
                 │ • 自定义 OCI 容器镜像      │
                 └───────────────────────────┘
```

### 2.1 设备纳管红线
- **K3s 与 Docker 并存的 Linux 主机**：只以 `k3s-knative` 类型接入，禁止同时再注册为纯 Docker 节点，防止内存超卖与端口冲突。
- **NAS / 存量纯 Docker 设备**：只部署轻量 Agent 容器（挂载本地 Docker Socket），不魔改宿主机内核，不暴露公网 Docker 端口；可设为平台超管私有节点池，不向普通注册用户开放。

---

## 3. 核心能力边界（一期包含 vs 明确不做）

### 一期包含
- **双轨运行形态**：
  1. **代码热加载轨道**：预置 `Node/Bun`、`Python` 通用运行时镜像；预装高频依赖并支持按依赖清单哈希缓存装包，业务代码变更 1～2 秒生效。
  2. **自定义镜像轨道**：支持部署任意 OCI 容器镜像（需按权限控制开放，用于重依赖/系统库如 ffmpeg 等场景）。
- **双底层驱动**：`docker` 驱动（`0 ↔ 1` 挂起唤醒、空闲自动停止、`always-on` 常驻）与 `k3s-knative` 驱动（`0 → N` 按并发自动扩缩容、版本灰度/回滚）。
- **双档内置数据层**：
  1. **默认档（零配置）**：Hub 内置轻量 HTTP 数据服务（KV 键值 + 轻量文档/表），通过环境变量自动注入容器，天然适配 K3s 多副本并发且不打爆数据库连接池。
  2. **进阶档（按需开通）**：对接共享 PostgreSQL 实例，按应用自动创建独立 Schema 与专属低权限角色并注入 `DATABASE_URL`。
- **完整多用户 + RBAC + PAT**：支持用户注册/登录、工作空间（Workspace）隔离、角色授权与面向 AI/CLI 的受限个人访问令牌（PAT）。
- **四类交互入口**：REST API、MCP 服务端（供 AI 直连）、CLI 命令行工具、Vue 3 极简只读 Web 状态页（看节点在线、应用状态、实时日志）。

### 一期明确不做（防范围蔓延）
- 不内置 ACME 自动签发泛域名证书（统一交由前置 Nginx/Caddy/Traefik 处理，保持 Hub 极简）。
- 不在纯 Docker 节点上自研跨机多副本负载均衡与调度器（真弹性统一由 K3s + Knative 承担）。
- 不做重型在线 Web IDE（AI 写代码与编辑走本地/MCP 闭环，Web 页仅只读观测）。
- 不内置云端 Docker 镜像构建集群（`docker build` 仍由 CI 或开发者完成，热加载轨道已解决 90% 快速发版需求）。
- **定时任务（Cron）与自定义独立域名绑定**规划至二期，一期聚焦 HTTP / WebSocket / SSE 函数与统一泛域名闭环。
- **代码包存储**：一期直接存放在 Hub 挂载的本地持久化卷目录（Agent 凭短期签名 URL 拉取，零额外组件），二期扩展支持外部 S3 / MinIO 对象存储。

---

## 4. 技术栈选型与工程规范

### 4.1 技术栈总览

| 模块 | 技术选型 | 选型理由 |
| :--- | :--- | :--- |
| **Hub 中心控制面** | **Go + GoFrame v2（`gf`）** | 严格遵守 GoFrame 脚手架与分层规范，内置 HTTP Server、参数校验、ORM、配置与日志体系，开发维护一致高效 |
| **Agent 节点代理** | Go（Docker Official SDK / Kubernetes `client-go`） | 轻量单二进制，支持 `linux/amd64` 与 `linux/arm64` 跨架构编译，可直接跑在纯 Docker/NAS 设备或 K3s Pod 中，不依赖本地数据库 |
| **长连接复用隧道** | WebSocket over TLS + `yamux` 多路复用 | 穿透前置 Nginx/Caddy 零障碍，单条加密连接同时承载控制指令与多路并发 HTTP 流量 |
| **主数据库与内置数据层** | **PostgreSQL（主库/SQL/集合）+ Redis（可选/推荐 KV 与分布式协调）** + `golang-migrate` 迁移 | PG 承载 Hub 元数据、轻量集合与应用独立 Schema；KV 抽象可插拔驱动，接入 Redis（兼容 Valkey / Redis Cluster）卸载高并发缓存压力并支持横向扩容，未配置 Redis 时自动降级回 PG |
| **K3s 弹性引擎** | K3s + Knative Serving + Kourier（轻量网关） | CNCF 成熟方案，提供标准并发驱动的 `0 → N` 扩缩容与请求队列唤醒 |
| **前端页面（Web 状态页）** | **Vue 3（`<script setup>` + TypeScript + Vite）** | 一期实现极简只读状态页（节点在线、应用列表、实时日志），独立前端工程规范化维护，支持静态构建后由 Hub 或前置反代托管 |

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
| **云关系数据库（SQL）** | **PostgreSQL 独立 Schema + `/data/v1/sql` HTTP 代理** | **函数计算层可 0→N 自由扩容**而不打爆 PG 连接数：由 Hub 共享连接池统一执行，每次请求在事务内通过 `SET LOCAL ROLE` + `SET LOCAL search_path` + `SET LOCAL statement_timeout` 实现内核级租户强隔离与超时保护；同时内网节点仍保留 `DATABASE_URL` 兼容传统 ORM。数据库侧支持从单 PG 平滑演进为**多 PG 实例池 / 读写分离 / 外部托管 PostgreSQL 集群**，函数代码零改动。 |
| **大文件 / 代码包（三期按需）** | **S3 兼容对象存储**（如自托管 MinIO / RustFS 或任意兼容 S3 协议的对象存储） | 独立水平扩容，同时可替代 Hub 本地卷存放热加载代码包，为 Hub 多副本解除磁盘单点。 |

**平台全链路自动扩容边界（如实对齐）：**
- **已支持 0→N 自动弹缩**：K3s 节点池上的全部业务云函数（基于 Knative Serving）。
- **单机按需 0↔1 启停**：纯 Docker 节点池（受单机定位约束，`max_scale` 固定上限 1；流量增大可一键迁移至 K3s 池获得 0→N）。
- **Hub 多副本水平扩容（已落地）**：多副本部署时通过共享 Redis 承担 **Agent 归属路由、分布式 Lua QPS 限流、分布式任务/结算防重锁、网关 60 分钟流量指标全局聚合、以及 Pub/Sub 热配置与缓存失效跨副本广播**，配合共享 S3 兼容对象存储存放代码包、云存储文件与静态站点产物，彻底消除控制面与网关进程内单点状态。
- **Hub 中枢总控 + 纯边缘零主库 Gateway 架构（已落地）**：
  - **Hub 角色隔离（`FNDECK_ROLE=all | control`）**：单机或小规模默认 `all`（兼容既有部署）；大规模可切为 `control` 中枢模式，Hub 关闭泛域名公网业务流量，仅暴露带鉴权的控制面入口（控制台、API、MCP、`/agent/connect`、`/gateway/connect`、`/data/v1/*`），确保单台低配总控不被公网业务洪峰或泛域名攻击拖垮。
  - **零主库纯边缘入口（`fndeck-gateway`）**：公网可水平部署 1～N 台独立边缘网关，启动仅需 `Hub 地址 + 网关凭据`，**不直连 PostgreSQL 与 Redis**；通过加密长连接接收 Hub 下发的全量/增量内存路由快照、SNI 证书、静态索引与安全策略，热路径 100% 纯内存查表，并支持排空维护（`/health` 自动返回 `503` 供外层负载均衡/CDN 自动摘流）。
  - **Hub 自动调度与 Agent 多隧道直连**：所有算力节点 Agent 始终只配置 **1 个 Hub 地址**；边缘网关上线、权重调整或进入排空维护时，Hub 自动通过 `sync_gateways` 下发分配清单，Agent 自动并发建立/摘除对应边缘网关的加密数据隧道。
  - **CC 清洗全网联防与排队削峰上报**：任一边缘网关清洗封禁恶意 IP 后去重排队上报 Hub，Hub 防抖合批秒级广播给**全部在线边缘网关与全部在线 Agent** 实现全网联防；访问日志通过有界优先级队列（优先保留 4xx/5xx 异常、匀速分片、失败回放退避）上报，分钟级统计与计费增量在边缘本地预聚合后低频批量上报，彻底防突发流量打爆总控与可观测后端。

### 4.5 统一单编排分级部署方案（一个 Compose 一键启停）

尽管引入了 Redis 等中间件，但**部署不增加心智负担**——全部基础服务收口在**同一份 `docker-compose.yaml`** 中管理，按需通过环境变量与 Compose `profiles` 分级启用：

| 部署档位 | 启动命令 | 包含容器 | 适用场景与说明 |
| :--- | :--- | :--- | :--- |
| **标准默认档（推荐）** | `docker compose up -d` | `hub` + `postgres` + `redis` | **一条命令全部拉起**，仅 3 个轻量容器（合计约 300MB 内存），共享内网、自动健康检查，开箱即享完整 Redis KV + PG 独立关系库 + `/data/v1/sql`。 |
| **极简降级档** | 去掉 `redis` 且留空 `FNDECK_REDIS_URL` | `hub` + `postgres` | 极低配机器仅需 2 个容器，KV 自动透明降级回 PG `app_kv`，无需改任何代码。 |
| **扩展对象存储档（可选）** | `docker compose --profile s3 up -d` | `hub` + `postgres` + `redis` + `minio/rustfs` | 需要本地自托管 S3 存储代码包或文件时按需开启；若直接使用外部 S3 兼容对象存储，只填 `.env` 环境变量，**无需多起容器**。 |
| **外接托管/集群档** | 修改 `.env` 连接串 | 仅 `hub`（可多副本） | 将 `FNDECK_DB_DSN` / `FNDECK_REDIS_URL` 指向外部高可用 PostgreSQL 集群与 Redis Cluster，编排与业务代码零改动平滑扩容。 |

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
4. **内网防护（防 SSRF 穿透）**：
   - 运行时容器默认放入隔离网段，禁止访问宿主机内网敏感地址（如本地 Docker Socket、云厂商 Metadata、宿主机管理后台端口），只允许访问公网及 Hub 显式注入的 `FNDECK_DATA_URL` / `DATABASE_URL`。
5. **凭据与密钥保护**：
   - 应用环境变量（如大模型 API Key）在 Hub 数据库中采用对称加密（AES-256-GCM）落盘，接口与日志永不回显明文。
   - 节点注册使用一次性签发令牌交换独立节点凭据，支持单节点随时吊销。

---

## 7. 建议代码目录规划（遵循 GoFrame v2 脚手架 + Vue 3 分离规范，暂不生成代码）

遵循“按职责拆成短小、独立模块，严格对齐 GoFrame v2 脚手架”的原则：

```text
fndeck/
├── server/                          # Hub 后端（标准 GoFrame v2 脚手架工程）
│   ├── main.go                      # Hub 主程序入口
│   ├── api/                         # 接口契约定义（v1 手写契约，接口文件由 gf gen ctrl 生成）
│   ├── cmd/
│   │   ├── migrate/                 # PostgreSQL 主数据库版本迁移命令入口
│   │   ├── agent/                   # 节点 Agent 轻量二进制入口（Docker / K3s 双驱动）
│   │   └── cli/                     # 开发者命令行工具 fndeckctl 入口
│   ├── hack/                        # GoFrame CLI 代码生成配置（config.yaml）
│   ├── internal/
│   │   ├── cmd/                     # Hub 启动命令、路由注册与中间件装配
│   │   ├── consts/                  # 全局常量与错误码定义
│   │   ├── controller/              # 薄控制器层（由 gf gen ctrl 生成骨架）
│   │   ├── service/                 # 核心业务层（auth/workspace/node/app/data/mcp 等按模块拆分）
│   │   ├── dao/                     # 数据访问层（由 gf gen dao 生成，严禁手改）
│   │   ├── model/
│   │   │   ├── do/                  # 数据操作对象（由 gf gen dao 生成，严禁手改）
│   │   │   └── entity/              # 数据表实体模型（由 gf gen dao 生成，严禁手改）
│   │   ├── gateway/                 # 泛域名流量网关、限流、访问控制与隧道转发
│   │   ├── tunnel/                  # Hub ↔ Agent 加密长连接与 yamux 多路复用协议
│   │   └── driver/                  # Agent 侧统一驱动接口与 docker / knative 双实现
│   └── manifest/
│       ├── config/                  # 基础配置模板（不含敏感凭据）
│       ├── migrations/              # PostgreSQL 版本化迁移脚本（*.up.sql / *.down.sql）
│       └── docker/                  # Hub / Agent 容器构建清单
├── web/                             # Vue 3 前端工程（一期极简只读状态页，TypeScript + Vite）
│   ├── src/                         # 组件、视图、API 封装与状态管理
│   └── package.json
├── runtimes/
│   ├── node/                        # 通用 Node/Bun 热加载运行时镜像与入口脚本
│   └── python/                      # 通用 Python 热加载运行时镜像与入口脚本
└── docs/                            # 架构、协议、API/MCP 与实施计划文档
```
