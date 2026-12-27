<p align="center">
  <img src="assets/logo.svg" alt="fndeck logo" width="140" height="140" />
</p>

<h1 align="center">fndeck</h1>

<p align="center">
  面向 AI 碎片化开发的轻量异构云函数与弹性服务底座
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue.svg" alt="License: MIT" /></a>
  <img src="https://img.shields.io/badge/Go-GoFrame%20v2-00ADD8.svg" alt="GoFrame v2" />
  <img src="https://img.shields.io/badge/Database-PostgreSQL-336791.svg" alt="PostgreSQL" />
  <img src="https://img.shields.io/badge/Frontend-Vue%203-42B883.svg" alt="Vue 3" />
</p>

---

## 核心定位

- 让 AI 开发的迷你项目与小工具能够通过 MCP / API 快速获得后端联网能力。
- 采用 **Hub 中枢总控（GoFrame v2 + PostgreSQL + Redis）+ 独立纯边缘入口网关（`fndeck-gateway`，零主库依赖）+ Agent 加密复用隧道** 架构，统一纳管 **K3s（Knative Serving `0 → N`）** 与 **纯 Docker 算力池（单机 `0 → N` 自动弹缩 + 跨多台服务器自动扩缩节点 + 零停机滚动更新）**。
- 面向大型项目与高并发长连接优化：统一收敛至**单一 HTTP/HTTPS/WebSocket 公网入口**（不暴露额外裸四层端口池，彻底规避端口冲突与攻击面扩大），Agent ↔ 边缘网关支持 **多通道并行 `yamux` 连接池**、WebSocket **原生 `Hijack` 零拷贝直通**（独立 5 万+ 长连接配额）、应用级 **粘性一致性哈希路由（如按 `room_id` 分房）**；内置 **WAF/CC 清洗全网联防、排队削峰日志上报与双链宿主防火墙隔离**。
- 支持 **代码热加载（Node/Bun/Python，含 Node ESM 第三方依赖兼容）+ 自定义 OCI 镜像 + 零容器静态站点托管**，内置 **KV（Redis/PG）+ 集合 + 独立 PostgreSQL Schema 与免驱动 HTTP SQL 代理** 数据层，提供 **多用户 + 空间/应用双层协作者 RBAC + 多空间动态作用域 PAT + OIDC 单点登录** 体系与 **Vue 3** 管理台。

## 设计文档索引

- [系统架构总览](docs/ARCHITECTURE.md) — Hub 中枢 + 独立边缘入口网关总体拓扑、单一 HTTP/HTTPS/WebSocket 入口、纯 Docker/K3s 双引擎 `0→N` 多实例、万级长连接与多层安全护栏
- [主库表结构设计](docs/DATABASE.md) — PostgreSQL 版本化迁移表结构（`000001`~`000021`，含边缘网关、节点地域亲和、跨节点多实例、自定义镜像启动命令、应用级协作者、KV 乐观锁版本、数据池、计费与审计）、索引与迁移工作流
- [通信协议与驱动规范](docs/PROTOCOL.md) — Hub/Edge Gateway/Agent 多通道 `yamux` 隧道协议、跨机/同机实例级粘性一致性哈希、WS 零拷贝直通、优雅排空 `/__drain`、Node ESM 依赖隔离与自定义 OCI 镜像沙箱、纯 Docker `0→N` 弹缩与双链防火墙
- [API 与 MCP 契约](docs/API-AND-MCP.md) — REST API、应用级协作者与用户搜索、PAT 作用空间管理、多实例与运行期 `/data/v1/endpoints` 自发现、PG Schema 代理与 13 个核心 MCP 工具定义（含仅限免费版的 `create_app`）
- [计费与商业化设计](docs/BILLING.md) — 个人账号按量计费、每日资源上限防刷（一期）与应用级包月套餐（二期）
- [云开发核心扩展规范](docs/CLOUD-DEV.md) — 应用级云存储、前端静态网页托管（含同域一体）与监控计费主动告警设计
- [实施路线图与验收标准](docs/ROADMAP.md) — M1~M11 里程碑与最新运行期/协作收口验收记录、端到端验收标准与后续规划
- [项目开发规范](AGENTS.md) — GoFrame v2、PostgreSQL 迁移、Vue 3 与 Git 提交红线

## 开源协议

本项目基于 [MIT License](LICENSE) 开源。
