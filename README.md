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
- 采用 **Hub 中枢总控（GoFrame v2 + PostgreSQL + Redis）+ 独立纯边缘入口网关（`fndeck-gateway`，零主库依赖）+ Agent 加密复用隧道** 架构，统一纳管 **K3s（基于 Knative Serving 实现 `0 → N` 动态扩缩容）** 与 **纯 Docker 设备（如 NAS、边缘或存量 Linux 主机，实现 `0 ↔ 1` 按需唤醒与休眠，无需公网端口）**。
- 算力节点 Agent 仅需配置单个 Hub 地址，边缘网关通过容器编排自上报外网地址或本机自动发现后，由 Hub 自动调度全网 Agent 并行建连；内置 **WAF/CC 清洗全网联防、排队削峰日志上报、跨应用响应与宿主网络双链防火墙隔离**。
- 支持 **代码热加载（Node/Bun/Python）+ 自定义镜像 + 零容器静态站点托管**，内置 **KV（Redis/PG）+ 集合 + 独立 PostgreSQL Schema 与免驱动 HTTP SQL 代理** 数据层，提供 **多用户 + RBAC + PAT + OIDC 单点登录** 体系与 **Vue 3** 管理台。

## 设计文档索引

- [系统架构总览](docs/ARCHITECTURE.md) — Hub 中枢 + 独立边缘入口网关总体拓扑、技术栈、多用户 RBAC 模型与多层安全护栏
- [主库表结构设计](docs/DATABASE.md) — PostgreSQL 版本化迁移表结构（含边缘网关、数据池、计费与审计）、索引与迁移工作流
- [通信协议与驱动规范](docs/PROTOCOL.md) — Hub/Edge Gateway/Agent 加密隧道协议、网关地址自上报与自动发现、双驱动网络隔离与通用运行时
- [API 与 MCP 契约](docs/API-AND-MCP.md) — REST API、内置轻量数据 API、PG Schema 分配与核心 MCP 工具定义
- [计费与商业化设计](docs/BILLING.md) — 个人账号按量计费、每日资源上限防刷（一期）与包月套餐/充值支付规划（二期）
- [云开发核心扩展规范](docs/CLOUD-DEV.md) — 应用级云存储、前端静态网页托管（含同域一体）与监控计费主动告警设计
- [实施路线图与验收标准](docs/ROADMAP.md) — M1~M10 阶段拆分、端到端验收标准与前置环境清单
- [项目开发规范](AGENTS.md) — GoFrame v2、PostgreSQL 迁移、Vue 3 与 Git 提交红线

## 开源协议

本项目基于 [MIT License](LICENSE) 开源。
