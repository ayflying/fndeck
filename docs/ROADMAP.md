# fndeck 一期实施路线图与验收标准

> 文档状态：讨论定稿（未进入编码）  
> 目标：按“先跑通最小闭环、再补齐 K3s 弹性与高级特性、最后收口可观测性”的三阶段节奏推进，每阶段均有明确的端到端可量化验收标准。

---

## 1. 阶段划分总览

| 阶段 | 核心目标 | 交付物 |
| :--- | :--- | :--- |
| **M1：核心闭环（纯 Docker + 隧道 + MCP）** | 按 GoFrame v2 脚手架搭好 Hub 与 PG 主库迁移底座，在纯 Docker 主机（如 NAS 或单台 Linux）上跑通“AI 写码 → 隧道公网访问 → 0↔1 唤醒休眠 → 内置 KV 存数据” | GoFrame v2 Hub 基础版、PG 迁移脚本、Docker Agent、Node/Python 通用运行时、多用户/RBAC/PAT、REST API + CLI + MCP |
| **M2：K3s 真弹性 + 双轨 + 进阶 PG** | 接入 K3s + Knative Serving 实现 `0 → N` 并发自动扩缩容，补齐依赖缓存、自定义镜像轨道与自动 PG Schema | K3s Knative Agent、依赖哈希缓存器、自定义镜像部署、PG Schema 自动分配器、节点池一键迁移 |
| **M3：Vue 3 只读状态页 + 安全加固 + 发布流水线** | 补齐 Vue 3 极简只读状态页、限流/安全审计压测、跨架构镜像与二进制发布脚本 | Vue 3 前端状态页、完整安全基线校验、Docker/K3s 部署清单与运维手册 |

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

**M1 验收标准（必须真实跑通）**：
- [ ] 在全新空 PostgreSQL 数据库上执行 `migrate up` 成功初始化全部表结构与注释，执行 `migrate down` 可干净回滚并再次 `up` 无报错，且 `gf gen dao` 生成代码无手工修改残留。
- [ ] 在无公网 IP 的纯 Docker 设备（如内网 NAS 或单台 Linux）启动 Agent，成功反向连回 Hub 且节点状态在线。
- [ ] 两个不同注册用户分别创建同名应用，验证域名互不冲突、彼此无法越权查看/修改对方应用与 KV 数据，且普通用户无法将应用调度到仅超管可见的私有节点池。
- [ ] AI 客户端通过 MCP 在 3 轮工具调用内完成：建应用 → 推一段读写 KV 的 Node/Python 代码 → 拿到公网地址请求验证数据读写成功。
- [ ] 应用空闲超过设定时间后，Docker 容器真实停止（内存释放）；再次发起并发 10 个请求，容器仅启动 1 个实例且全部请求成功返回无 502 丢包。
- [ ] 故意推送包含死循环或内存泄漏的测试函数，验证容器被硬限制及时止损，宿主机与同机其他应用不受影响。

---

### M2：K3s + Knative 真弹性与进阶能力
**开发范围**：
1. **K3s Agent（`k3s-knative` 驱动）**：对接 Knative Serving CRD，自动创建 Workspace 隔离命名空间、`ResourceQuota`、`NetworkPolicy`、`Knative Service`。
2. **依赖清单哈希缓存**：支持热加载应用声明额外 `package.json` / `requirements.txt`，按依赖哈希缓存复用，回传装包日志。
3. **自定义镜像轨道**：支持白名单策略下直接部署 OCI 容器镜像（兼容 Docker 与 K3s 两种驱动）。
4. **进阶 PostgreSQL Schema 分配**：开启选项后自动建隔离 Schema 与低权限角色并注入 `DATABASE_URL`。
5. **跨节点池一键迁移**：支持通过改配将同一个热加载应用从 `docker` 池平滑迁至 `k3s-knative` 池，访问域名不变。

**M2 验收标准（必须真实跑通）**：
- [ ] 在 K3s + Knative 测试集群接入 Agent，发布热加载应用后无流量自动缩容至 `0` Pod。
- [ ] 压测发起高并发请求，验证 Knative 自动从 `0` 扩容至多副本（如 `3～5` 个 Pod），所有副本通过内置数据 API 读写同一份数据无锁库、无错乱。
- [ ] 提交带额外依赖的代码包：首次装包成功并记录耗时；修改业务代码不改依赖再次发布，验证命中缓存 `deps_cache_hit=true` 且秒级生效。
- [ ] 开启进阶 PG Schema 后，验证应用容器只能读写自身 Schema，尝试访问其他应用 Schema 被数据库权限拒绝。
- [ ] 将 M1 在纯 Docker 节点上创建的热加载应用一键切换至 K3s 池，代码零改动且对外访问地址与内置 KV 数据保持连续可用。

---

### M3：Vue 3 只读状态页、安全基线与交付收尾
**开发范围**：
1. **Vue 3 极简只读 Web 状态页（`web/`）**：采用 Vue 3（`<script setup>` + TypeScript + Vite）开发，提供登录查看在线节点池、应用运行状态/副本数、实时日志流（SSE）与脱敏配置概览；构建静态产物可由 Hub 托管或前置反代直接提供。
2. **安全与运维收口**：日志自动脱敏（防误打印密钥）、SSRF 内网网段屏蔽验证、优雅停机、审计日志基础记录。
3. **构建与部署文档**：提供 `linux/amd64` 与 `linux/arm64` 交叉编译脚本、Hub/Agent 容器编排模板（含前置 Nginx/Caddy 泛域名反代与启动迁移流程）、纯 Docker 节点接入指南与 K3s Knative 一键安装指南。

**M3 验收标准（必须真实跑通）**：
- [ ] 访问 Vue 3 只读状态页，能实时看到纯 Docker 与 K3s 节点在线状态、应用启停与实时日志流，且无任何密文泄露。
- [ ] 从零按部署文档在全新 Linux K3s 节点与纯 Docker 节点完成部署接入，全部健康检查通过。

---

## 3. 前置环境准备清单（动工前确认）

进入 M1/M2 开发与验证前，需要具备以下基础资源：
1. **一个可控域名与泛域名解析**：例如 `*.fn.<你的域名>` 解析至部署 Hub 的前置反代服务器（Nginx/Caddy 配置泛域名 HTTPS 证书）。
2. **一台部署 Hub 的 Linux 主机**：具备公网入口，运行 Hub 二进制与 PostgreSQL 实例（兼供元数据、内置数据层与进阶 PG Schema 使用）。
3. **两类验证节点**：
   - 纯 Docker 验证节点（NAS 或测试 Linux Docker 主机）
   - K3s 验证节点（安装 K3s + Knative Serving + Kourier，用于 M2 真实验收）
4. **私有或公共容器镜像仓库**：用于存放 `fndeck/hub`、`fndeck/agent`、`fndeck/runtime-node`、`fndeck/runtime-python` 镜像。
