# AGENTS.md - fndeck 项目开发规范

本文档为在 `fndeck` 仓库中工作的开发者与 AI 编程助手提供统一的工程规范与行为边界。

---

## 1. 语言与沟通规范

- 全程使用中文（简体）进行交流、编写代码注释、文档和 Git 提交信息；必要英文技术术语可保留，但应清晰表达业务含义。
- 先对齐边界与设计再改代码，拒绝私自添加未约定功能。
- **每次功能改动较大时，自动同步更新 `README.md` 与 `docs/` 对应文档**（涉及架构拓扑、接口契约、表结构、安全策略或部署方式时无需额外提醒）；**文档中严禁附带具体商业产品或商业云厂商名称**，统一使用通用技术术语与开源协议名称。
- **每次修改 Agent 或边缘网关的容器编排参数、权限或环境变量时，必须同步更新新建节点/边缘网关的编排生成器与参考清单**（`web/src/utils/nodeManifest.ts`、`web/src/components/nodes/EdgeGatewayDeployModal.vue`、`server/manifest/deploy/k3s-agent.yaml`、`server/manifest/docker/docker-compose.example.yaml`），确保用户创建新节点时拿到的是最新编排与说明。

---

## 2. 技术栈与项目边界

- **后端（`server/`）**：Go + **GoFrame v2（`gf`）**，严格遵循 GoFrame 脚手架与分层规范。
- **主数据库**：优先使用 **PostgreSQL**，通过 `golang-migrate` 管理版本化迁移脚本（`server/manifest/migrations/*.up.sql` / `*.down.sql`）。
- **节点代理（`server/cmd/agent`）**：轻量 Go 二进制，统一支持 `docker`（纯 Docker / NAS 设备，按需授予 `NET_ADMIN` 维护租户隔离防火墙）与 `k3s-knative`（K3s + Knative Serving）双驱动。
- **纯边缘入口网关（`server/cmd/gateway`）**：零主库/零 Redis 依赖的独立公网入口进程，支持容器编排自上报地址、全内存路由与 SNI 证书、WAF/CC 全网联防及排队削峰上报。
- **前端（`web/`）**：**Vue 3（Composition API + `<script setup>`）+ TypeScript + Vite**。
- **通用运行时（`runtimes/`）**：Node/Bun 与 Python 热加载运行时镜像。

设计依据详见：
- [系统架构总览](docs/ARCHITECTURE.md)
- [主库表结构设计](docs/DATABASE.md)
- [通信协议与驱动规范](docs/PROTOCOL.md)
- [API 与 MCP 契约](docs/API-AND-MCP.md)
- [一期实施与验收计划](docs/ROADMAP.md)

---

## 3. GoFrame v2 后端开发红线

1. **脚手架与代码生成**：
   - 使用 `gf init` 初始化 `server/` 工程。
   - `api/*/v1/*.go` 手动维护请求/响应结构体与校验标签；`api/*/*.go` 接口文件与控制器骨架通过 `gf gen ctrl` 生成。
   - `internal/dao/`、`internal/model/do/`、`internal/model/entity/` 全部通过 `gf gen dao` 自动生成，**严禁手工创建或修改生成文件**。
2. **分层职责**：
   - `internal/controller/` 保持轻薄，只做参数接收与响应封装，不堆积业务逻辑。
   - 业务逻辑统一放在 `internal/service/`，按领域拆成短小独立文件，不额外叠加 `logic/` 转发层。
3. **ORM 与错误处理规范**：
   - 数据库写入、更新和条件筛选**必须使用 `do` 结构体**（`internal/model/do/`），严禁使用 `g.Map` 拼接不受控字段。
   - 业务表标准 `created_at`、`updated_at`、`deleted_at` 由 GoFrame ORM 自动维护，**严禁手工设置时间字段或手写 `deleted_at IS NULL`**；删除统一调用 `Delete()` 触发软删除。
   - 错误统一使用 `gerror` 包装，保留错误码与堆栈。
4. **PostgreSQL 迁移流程**：
   - 任何表结构变更必须新增成对 `*.up.sql` / `*.down.sql` 迁移文件，并为每张表及核心字段写明中文 `COMMENT`。
   - 固定流程：**编写迁移 SQL → 执行 `cmd/migrate -action up` → 执行 `gf gen dao` → 跑回归测试**。
   - 禁止把数据库密码、JWT 密钥、加密主密钥写入 `manifest/config/config.yaml` 或容器镜像，一律走 `.env` 或部署环境变量。

---

## 4. 模块化与代码质量要求

- **成熟中间件优先（严禁重复造轮子）**：凡是成熟开源中间件能更方便、稳定解决的能力，一律直接复用现成中间件并仅编写薄适配层，不在业务代码里自研基础设施内核：
  - 域名入口 / HTTPS 证书 / 负载均衡 / 网关限流 → 交由前置反向代理（Caddy / Nginx / Traefik）；
  - 分布式缓存 / 分布式锁 / 事件广播 / 异步任务队列 → 直接复用 Redis / Valkey（及成熟队列/消息组件如 Redis Stream / Asynq / NATS）；
  - 可观测指标聚合 / 日志检索 / 链路追踪与复杂告警 → 交由标准 OTLP 可观测中间件（如 OpenObserve / Prometheus），避免自建时序聚合引擎；
  - 数据库高可用 / 连接池 / 读写分离 / 分库分片 → 交由 PostgreSQL 生态组件（如 PgBouncer / 主从只读 / CloudNativePG / Citus）；
  - 文件与静态产物存储 → 直接对接标准 S3 兼容对象存储（如 MinIO / RustFS）；
  - 后续长连接推送、统一终端认证等能力同理，优先集成成熟开源中间件，不从零手写协议。
- 按职责拆成短小、独立的模块与多文件，避免失控单文件导致功能耦合与并行修改冲突。
- 共用逻辑统一抽取复用，修复一处全局生效，禁止复制粘贴重复实现。
- 关键逻辑、并发控制（如唤醒 `singleflight`、隧道复用、多租户隔离边界）必须写明中文注释，解释设计原因与边界条件。
- 多用户与容器安全红线不可弱化：严禁普通用户挂载宿主机目录、开启特权容器、跨空间访问数据或回显敏感环境变量明文。

---

## 5. Vue 3 前端规范（`web/`）

- 统一使用 Vue 3 `<script setup lang="ts">`，逻辑复用到 `composables/`，接口统一收口到 `api/`。
- **全站全屏流式宽度红线**：所有页面（包含官网首页、公开开发文档页、控制台全部业务页面）统一采用全屏宽度（`width: 100%` + 响应式左右内边距），**严禁为页面级主容器设置 `max-width` / `max-w-*`（如 `1240px`、`max-w-7xl` 等）限制网页宽度**（仅弹窗模态框、登录表单卡片和表格单元格截断除外）。
- **表单简洁与按需 Tips 规范**：表单项标签保持简短清晰，严禁在标签或输入框下方堆砌大段说明文字撑乱版面；需要补充详细说明的字段统一使用 `FormField` 的 `help` 属性在标签旁渲染紧凑 `?` 按钮，点击弹出 Tips 气泡查看。
- **全局状态语义与视觉统一标准**：所有页面状态徽章、筛选器、进度条与统计图表必须严格复用 `web/src/utils/statusStandard.ts`（详见 [全局状态语义与视觉标准](docs/STATUS-STANDARD.md)）定义的 7 大语义色阶（`success` 绿 / `info` 青蓝 / `sleep` 紫罗兰 / `processing` 蓝+呼吸点 / `warning` 琥珀橙 / `danger` 红 / `neutral` 石板灰），严禁在组件内散写十六进制色值或将不同状态混用同一颜色。
- 一期聚焦极简只读状态页（节点在线、应用列表与状态、实时日志流），不擅自膨胀为重型在线 IDE。

---

## 6. 验证与 Git 提交规范

- 改动完成后必须运行对应静态检查与测试（如 `go vet ./...`、`go test ./...`、前端 `build` / 类型检查）；涉及数据库或容器行为时必须做端到端真实验证。
- 提交信息统一使用中文，保留 Conventional Commits 前缀（如 `feat:`、`fix:`、`docs:`、`chore:`），正文说明改动范围、是否涉及数据库迁移或接口变更以及已执行的验证。
- 精确暂存本次改动文件，禁止把 `.env`、临时构建产物或无关修改混入提交。
