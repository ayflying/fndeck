<p align="center">
  <img src="assets/logo.svg" alt="fndeck logo" width="132" height="132" />
</p>

<h1 align="center">fndeck</h1>

<p align="center">
  <strong>面向 AI 碎片化开发与高并发实时服务的轻量异构云函数与弹性服务底座</strong>
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue.svg" alt="License: MIT" /></a>
  <img src="https://img.shields.io/badge/Go-GoFrame%20v2-00ADD8.svg" alt="GoFrame v2" />
  <img src="https://img.shields.io/badge/Database-PostgreSQL%2019-336791.svg" alt="PostgreSQL 19" />
  <img src="https://img.shields.io/badge/Cache-Redis%20%2F%20Valkey-DC382D.svg" alt="Redis / Valkey" />
  <img src="https://img.shields.io/badge/Frontend-Vue%203-42B883.svg" alt="Vue 3" />
  <img src="https://img.shields.io/badge/AI-MCP%20Ready-6366F1.svg" alt="MCP Ready" />
</p>

---

## 项目简介

**fndeck** 是一套可完全自托管的云函数与弹性应用运行底座，既面向 **AI 辅助开发的迷你项目与工具**（让 AI 通过 MCP / REST API 在数秒内完成建应用、推代码、配数据层、获得公网 HTTPS 与查日志修 Bug），也面向 **中大型实时/联机后端服务**（提供跨机 `0 → N` 多实例弹缩、零停机滚动更新、万级 WebSocket 长连接与粘性分房路由）。

- **一套底座，纳管异构算力**：同时纳管 **K3s + Knative Serving 集群** 与 **无 K3s 的纯 Docker / NAS / 内网服务器**；算力节点仅需出站回连单一 Hub，无需暴露宿主机公网端口。
- **控数分离，单入口高并发**：Hub 可切换纯中枢总控模式（`FNDECK_ROLE=control`），公网可水平部署 1～N 台零主库、零 Redis 的纯边缘入口网关（`fndeck-gateway`），全平台统一收敛至 **单一 HTTP / HTTPS / WebSocket 入口**，彻底规避额外裸端口冲突与暴露面风险。
- **开箱即用，成熟中间件优先**：拒绝在业务层重造轮子，直接编排复用 PostgreSQL、Redis / Valkey、标准 S3 兼容对象存储（如 MinIO / RustFS）与 OTLP 可观测后端（如 OpenObserve / Prometheus），单份 Compose 文件一键启停。

---

## 系统架构总览

<p align="center">
  <img src="assets/architecture.svg" alt="fndeck 系统总体架构图" width="100%" />
</p>

### 架构核心亮点

1. **单一中枢总控 + 纯边缘零主库网关（控数分离）**
   - `fndeck Hub` 聚焦控制面、调度、内置数据层与计费审计，支持无状态多副本水平扩容（共享 Redis 协调与 Pub/Sub 集群总线）。
   - `fndeck-gateway` 仅凭 Hub 地址与令牌启动，不直连主库或 Redis，热路径 100% 纯内存查表（路由快照、原生 SNI HTTPS 证书、静态站点 LRU 缓存），支持容器编排自上报地址与一键排空摘流（`/health` 返回 `503`）。
   - 所有算力节点 Agent 始终只配置 **1 个 Hub 地址**，Hub 在边缘网关上线/调权/排空时自动下发 `sync_gateways` 清单，Agent 按需懒扩并行建立 1～16 条 `WSS + yamux` 数据隧道。
2. **双引擎 `0 → N` 弹性多实例与零停机滚动更新**
   - **纯 Docker 算力池**：解除单机单实例限制，支持单机并发自动弹缩（`0 → N`）、多台 Docker 服务器跨机自动扩缩节点，以及严格的 `maxSurge=1, maxUnavailable=0` 零停机逐个滚动更新（先启新副本健康就绪再切流，向旧副本发 `/__drain` 优雅排空；首副本失败自动回滚保留全部旧副本）。
   - **K3s + Knative 弹性池**：基于 Knative Serving CRD 实现标准并发弹缩、Revision 就绪校验与秒级回滚；热加载应用可在纯 Docker 池与 K3s 池之间连同数据一键迁移。
3. **万级长连接与实例级粘性分房路由**
   - WebSocket 经边缘网关原生 `Hijack()` 零拷贝直通，与普通 HTTP 短连接拆分独立并发配额（单网关默认支持 `50,000+` 长连接），租户容器默认放开 `nofile=65535`。
   - 支持 `least_conn`、`round_robin` 与 `consistent_hash`（Jump Consistent Hash，按 `query:room_id` / `header:X-Room-ID` / `cookie:sid` / `client_ip` 实现跨机 + 同机实例级精准分房），并支持 `X-Fndeck-Instance` 定向与运行期 `/data/v1/endpoints` 实例自发现。
4. **分级数据层、O(1) 原子 KV 与数据节点 Agent 就近代理**
   - **内置 KV（Redis / Valkey 优先，无 Redis 降级 PG）**：采用同槽位容量元键 + 4 段极短 O(1) Lua（`EVALSHA` 1 次 RTT），取消新建键 `SCAN` 与键数硬封顶，改按字节容量与 RU/WU 计量，原生支持 `nx` 分布式租约锁、`expected_version` 乐观锁 CAS、`PATCH` 顶层字段合并与 `INCR` 原子增减；`FNDECK_DATA_TOKEN` 鉴权走 60 秒内存缓存 + 集群失效广播。
   - **独立 PostgreSQL Schema 与 Redis 双协议就近代理（HTTP API + 原生线协议任选）**：托管 PG / Redis 所在节点的 `fndeck-agent` 默认开启 HTTP（`:18081`）、PG v3（`:15432`）与 Redis RESP（`:16379`）三协议就近代理，底层真实数据库端口与密码永不暴露给业务容器；开发者与 AI 可按需选择免驱动 HTTP 接口（`FNDECK_DATA_URL` 调 `/data/v1/sql`、`/sql/batch`、`/kv/*`）或原生标准协议直连体验（自动注入 `DATABASE_URL` + `FNDECK_PG_*` 与 `REDIS_URL` + `FNDECK_REDIS_*`，零改造兼容 ORM、原生驱动与第三方开源容器镜像）；由 Hub 下发最小权限快照，Agent 本地精准计量 RU/WU 随心跳上报，欠费/冻结/迁移秒级拦截并主动踢断长连接，彻底卸载 Hub 数据面压力。

---

## 核心能力全景

| 能力域 | 核心特性 |
| :--- | :--- |
| **三轨运行形态** | ① **代码热加载轨道**：预置 Node / Bun / Python 通用镜像，兼容 Web Fetch、Express、FastAPI、Flask 与原生 WebSocket 写法，按依赖清单哈希只读缓存（支持 Node ESM 双挂载），业务改码 1～2 秒上线；<br>② **自定义 OCI 镜像轨道**：支持任意编译型语言/重依赖容器镜像、持久化覆盖启动命令与同标签 `PullAlways` 强制拉取；<br>③ **零容器静态托管轨道**：边缘网关内存 LRU 直接响应，支持 SPA 回退与同域 `/api/*` + WebSocket 混合透传 |
| **高并发与省流治理** | 并行多通道按需懒扩 `yamux` 隧道、WS 零拷贝、同 `region` 地域亲和调度、SHA-256 路由快照判重（无变更 0 字节跳过）、`>1KB` 自动 Gzip 压缩、差量心跳与有界优先级日志队列削峰上报 |
| **内置云开发数据层** | Redis/PG 双后端原子 KV、PG JSONB 轻量集合、独立 PG Schema（HTTP SQL 事务代理 + 付费套餐可计费 `DATABASE_URL` 直连）、应用云存储 `/data/v1/files`、独立 PG/Redis 数据资源池纳管与一键全量跨池迁移 |
| **安全边界与多层防线** | 泛域名隔离（`<app>-<ws>.fn.<domain>`）、入口 WAF/CC 清洗全网秒级联防广播、响应头清洗防跨子域 Cookie 投毒、Docker 双链 `iptables` 宿主与出站隔离（`FNDECK-APP-EGRESS`/`INPUT`，最小权限 `cap_add: [NET_ADMIN]`）、K3s `NetworkPolicy`、AES-256-GCM 密文环境变量与日志自动脱敏 |
| **多租户、协作与计费** | 多用户 + 工作空间级 / 单应用级双层协作者 RBAC（支持按昵称/用户名/邮箱搜索选人）、多空间动态作用域 PAT、OIDC 单点登录、自定义域名原生 SNI HTTPS 热加载、分布式防重 Cron、应用级包月套餐 + 超额转按量计费、独立两级防刷保护、OTLP 费用去向分析与 Webhook 主动告警 |
| **多端统一入口** | **MCP 服务端（13 个核心工具，全量上传支持分片）**、标准 REST API（OpenAPI）、**`fndeckctl` CLI**、**Vue 3 全屏管理控制台** |

---

## 技术栈

| 模块 | 技术选型 | 说明 |
| :--- | :--- | :--- |
| **Hub 控制面** | Go + GoFrame v2（`gf`） | 严格遵循 GoFrame 脚手架分层，支持 `FNDECK_ROLE=all \| control` 与多副本水平扩展 |
| **纯边缘入口网关** | Go（`fndeck-gateway`） | 零主库 / 零 Redis 依赖，独立公网水平扩展，原生 SNI / WS Hijack / 粘性哈希 / WAF 联防 |
| **节点代理 Agent** | Go（Docker SDK + `client-go`） | 单二进制支持 `docker` 与 `k3s-knative` 双驱动，覆盖 `linux/amd64` 与 `linux/arm64` |
| **主库与数据层** | PostgreSQL 19 + Redis / Valkey | `golang-migrate` 版本化迁移（`000001`~`000022`），Redis 支持单机 / 哨兵 / Cluster，未配置可降级 PG |
| **对象存储与观测** | S3 兼容存储 + OTLP | 零外部重型 SDK 标准 S3 v4 签名（MinIO / RustFS / 本地卷）+ 标准 OTLP 批量上报 |
| **管理控制台** | Vue 3 + TypeScript + Vite | `<script setup>` 组合式架构，覆盖实时仪表盘、节点/网关调度、数据池、SQL/KV 调试、账单与审计 |

---

## 快速开始

仓库在 [server/manifest/docker/docker-compose.example.yaml](server/manifest/docker/docker-compose.example.yaml) 提供统一单编排模板，按需通过环境变量与 Compose `profiles` 分级启用：

### 1. 准备环境变量

```bash
cd server/manifest/docker
cp docker-compose.example.yaml docker-compose.yaml
# 在同目录创建 .env 文件，至少填写以下必填项（严禁提交 .env 到仓库）：
# POSTGRES_PASSWORD=请替换为强密码
# FNDECK_MASTER_KEY=请替换为32字节随机加密主密钥
# FNDECK_JWT_SECRET=请替换为随机JWT签名密钥
# FNDECK_BASE_DOMAIN=fn.example.com
# FNDECK_HUB_INTERNAL_URL=https://fn.example.com
```

### 2. 按需选择部署档位

| 部署档位 | 启动命令 | 包含组件 | 适用场景 |
| :--- | :--- | :--- | :--- |
| **标准默认档（推荐）** | `docker compose up -d` | `hub` + `postgres` + `redis` | 一条命令拉起完整能力（含 Redis O(1) Lua KV + 独立 PG Schema + `/data/v1/sql`），启动时自动执行数据库迁移 |
| **极简降级档** | 去掉 `redis` 并留空 `FNDECK_REDIS_URL` | `hub` + `postgres` | 极低配主机仅需 2 个容器，KV 自动透明降级回 PG `app_kv` |
| **扩展 S3 存储档** | `docker compose --profile s3 up -d` | 上述 + 本地 S3 兼容对象存储 | 需要本地对象存储托管代码包、静态站与云存储文件时按需开启（外接现成 S3 仅填 `.env` 即可） |
| **控数分离 + 纯边缘网关档** | Hub 设 `FNDECK_ROLE=control`；边缘机跑 `docker compose --profile gateway up -d` | 独立 `fndeck-gateway`（零主库依赖） | 生产推荐：在管理台注册边缘网关拿到令牌，在边缘编排配 `FNDECK_PUBLIC_URL` 即可自动上报并调度全网 Agent 建连 |

### 3. 接入算力节点

1. 打开 Web 控制台（默认 `http://<服务器IP>:8000`），完成首个管理员账号初始化。
2. 在「节点池与算力节点」新建节点池（`docker` 或 `k3s-knative`）并登记节点，管理台会自动生成包含最新权限与环境变量的一键容器编排 / Kubernetes 清单（参考 [server/manifest/deploy/k3s-agent.yaml](server/manifest/deploy/k3s-agent.yaml)）。
3. 算力节点启动后主动出站回连 Hub，管理台显示在线即可开始通过 Web 或 MCP 部署应用。

---

## AI 原生 MCP 工作流

Hub 直接暴露标准 MCP 端点（支持 Streamable HTTP / SSE，凭个人访问令牌 `PAT` 鉴权；`fndeckctl mcp stdio` 支持本地 Stdio 桥接），内置 **13 个核心工具**：

- **发现与创建**：`list_workspaces`、`list_nodes`、`list_apps`、`create_app`（强制免费版且关闭超额按量，零误扣费风险）
- **构建与发布（全量支持分片上传）**：`prepare_deploy_upload`（支持 `code`/`static`/`file` 三类目标，兼具 HTTP 分片直传与同工具 `action=upload_part/complete` 分片合并）、`deploy_code`、`deploy_image`、`deploy_static`
- **配置、数据与排障**：`set_env`、`query_kv`、`query_app_sql`、`get_logs`（自动密钥脱敏）、`manage_cron`

**典型 4 步闭环**：
1. AI 调用 `create_app(slug="score-board", mode="code", runtime="node")` 创建免费版应用并获取公网地址（或在管理台选择付费套餐以解锁更高配额与 PG 直连）；
2. AI 调用 `deploy_code` 推送业务源码与可选依赖清单，1～2 秒完成上线；
3. AI 直接请求公网地址自测，如有报错调用 `get_logs` 拉取堆栈并即时修复重发；
4. AI 调用 `query_kv` / `query_app_sql` 校验数据落库结果，完成交付。

---

## 目录结构

```text
fndeck/
├── assets/                          # 品牌 Logo 与 SVG 系统架构图
├── docs/                            # 完整系统架构、数据库、协议、API/MCP、计费与路线图文档
├── runtimes/                        # Node / Bun / Python 免构建热加载通用运行时镜像
├── server/                          # 后端（Go + GoFrame v2 脚手架工程）
│   ├── api/                         # REST 接口契约（v1 手写结构 + gf gen ctrl 生成接口）
│   ├── cmd/                         # migrate / agent / gateway / cli 多入口程序
│   ├── internal/
│   │   ├── controller/              # 薄控制器层
│   │   ├── service/                 # 核心业务服务（app/appdata/billing/pgschema/gatewaymgr/secguard 等）
│   │   ├── dao/ & model/            # gf gen dao 自动生成数据层与实体
│   │   ├── gateway/ & edgegateway/  # Hub 内置网关与纯边缘零主库网关引擎
│   │   ├── tunnel/                  # 多通道并行 yamux 隧道、压缩与调度控制面
│   │   └── driver/                  # docker（0→N 多实例 + 双链防火墙）与 knative 双驱动
│   └── manifest/                    # PostgreSQL 版本化迁移脚本、配置模板与部署清单
└── web/                             # Vue 3 + TypeScript + Vite 全屏管理控制台
```

---

## 设计文档索引

- [系统架构总览](docs/ARCHITECTURE.md) — Hub 中枢 + 独立边缘入口网关总体拓扑、单一 HTTP/HTTPS/WebSocket 入口、纯 Docker/K3s 双引擎 `0→N` 多实例、万级长连接与多层安全护栏
- [主库表结构设计](docs/DATABASE.md) — PostgreSQL 版本化迁移表结构（`000001`~`000022`，含边缘网关、节点地域亲和、跨节点多实例、自定义镜像启动命令、应用级协作者、KV 乐观锁版本、套餐 PG 直连门禁、数据池、计费与审计）、索引与迁移工作流
- [通信协议与驱动规范](docs/PROTOCOL.md) — Hub/Edge Gateway/Agent 多通道 `yamux` 隧道协议、跨机/同机实例级粘性一致性哈希、WS 零拷贝直通、优雅排空 `/__drain`、Node ESM 依赖隔离与自定义 OCI 镜像沙箱、纯 Docker `0→N` 弹缩与双链防火墙
- [API 与 MCP 契约](docs/API-AND-MCP.md) — REST API、应用级协作者与用户搜索、PAT 作用空间管理、多实例与运行期 `/data/v1/endpoints` 自发现、PG Schema 代理与直连计费治理、13 个核心 MCP 工具定义
- [计费与商业化设计](docs/BILLING.md) — 个人账号按量计费、PG 原生统计增量计量与欠费封号、两级防刷保护与应用级包月套餐
- [云开发核心扩展规范](docs/CLOUD-DEV.md) — 应用级云存储、前端静态网页托管（含同域一体）与监控计费主动告警设计
- [实施路线图与验收标准](docs/ROADMAP.md) — M1~M11 里程碑与最新运行期/计费/协作收口验收记录、端到端验收标准与后续规划
- [项目开发规范](AGENTS.md) — GoFrame v2、PostgreSQL 迁移、Vue 3 与 Git 提交红线

---

## 开源协议

本项目基于 [MIT License](LICENSE) 开源。
