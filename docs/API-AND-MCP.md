# fndeck REST API、内置数据接口与 MCP 契约

> 文档状态：讨论定稿（未进入编码）  
> 目标：统一定义面向开发者/CLI 的 REST API、面向 AI 的 MCP 工具集，以及面向迷你项目代码的内置轻量数据 API 契约。  
> 实现约定：全部 REST 接口按 GoFrame v2 规范在 `server/api/*/v1/*.go` 定义请求/响应结构体（含 `g.Meta` 路由、HTTP 方法与 `v:` 校验规则），通过 `gf gen ctrl` 生成接口与控制器骨架，并使用 GoFrame 标准响应中间件统一包装返回。

---

## 1. 认证与鉴权体系

### 1.1 两类访问凭据
1. **用户会话令牌（JWT）**：供 Web 只读状态页与账号管理接口使用，通过 `POST /api/v1/auth/login` 获取。
2. **个人访问令牌（PAT，前缀 `fnd_`）**：供 AI 客户端（MCP）与 CLI 工具使用，在请求头以 `Authorization: Bearer fnd_xxxx` 传递。
   - 每个 PAT 明确绑定：`user_id`、`workspace_id`（可限定单个空间）、`scopes`（权限集合，如 `apps:read`、`apps:write`、`logs:read`、`env:write`、`kv:read`）、`expires_at`。

### 1.2 账号与空间基础接口
| 方法 | 路径 | 说明 | 权限要求 |
| :--- | :--- | :--- | :--- |
| `POST` | `/api/v1/auth/register` | 注册新用户（受全局注册开关控制），自动创建个人空间 | 公开 |
| `POST` | `/api/v1/auth/login` | 邮箱/用户名密码登录，签发 JWT | 公开 |
| `GET` | `/api/v1/workspaces` | 列出当前用户所属工作空间与角色 | 已登录 |
| `POST` | `/api/v1/workspaces/{ws}/members` | 邀请成员并分配角色（`developer` / `viewer`） | `workspace_owner` |
| `POST` | `/api/v1/tokens` | 创建受限 PAT（明文仅创建时返回一次） | 已登录 |
| `DELETE` | `/api/v1/tokens/{id}` | 吊销指定 PAT | 本人或超管 |

---

## 2. 平台管理与节点池接口

| 方法 | 路径 | 说明 | 权限要求 |
| :--- | :--- | :--- | :--- |
| `POST` | `/api/v1/admin/node-pools` | 创建/更新节点池与空间可见白名单（如把私有 Docker/NAS 池设为仅超管可见） | `super_admin` |
| `POST` | `/api/v1/admin/nodes/bootstrap-token` | 签发一次性 Agent 接入令牌（指定归属节点池与驱动类型） | `super_admin` |
| `GET` | `/api/v1/nodes` | 查看当前空间有权调度的在线节点池及健康概览 | `viewer+` |

---

## 3. 应用与发版 REST API

所有应用资源均严格归属工作空间 `/api/v1/workspaces/{ws}/apps`：

| 方法 | 路径 | 说明 | 权限要求 |
| :--- | :--- | :--- | :--- |
| `POST` | `/apps` | 创建迷你应用（指定名称、运行轨道 `code`/`image`、运行时 `node`/`python`、节点池、访问模式、是否开启 PG Schema） | `developer+` |
| `GET` | `/apps` | 列出空间内应用、公网 URL、状态与当前副本数 | `viewer+` |
| `GET` | `/apps/{app}` | 查看应用详情、版本历史、配额与存储连接状态 | `viewer+` |
| `PATCH` | `/apps/{app}` | 修改扩缩容策略、访问控制或**切换目标节点池（一键迁移）** | `developer+` |
| `DELETE` | `/apps/{app}` | 销毁应用（支持参数 `keep_data=true/false`） | `workspace_owner` |
| `POST` | `/apps/{app}/releases/code` | 上传代码包与可选依赖清单，触发热加载发版 | `developer+` |
| `POST` | `/apps/{app}/releases/image` | 提交自定义镜像地址与启动参数发版（需开启对应权限） | `developer+` |
| `POST` | `/apps/{app}/rollback` | 回滚到指定或上一个稳定版本 | `developer+` |
| `PUT` | `/apps/{app}/env` | 批量新增/更新/删除加密环境变量（仅返回键名，不回显明文） | `developer+` |
| `GET` | `/apps/{app}/logs` | 查询最近 N 行运行日志或装包日志（支持 `follow=true` SSE 流） | `viewer+` |

---

## 4. 内置轻量数据层契约（供迷你项目运行期调用）

### 4.1 默认档：内置 KV 与轻量表 HTTP API
容器内代码无需安装数据库驱动，直接使用 `FNDECK_DATA_URL` 与 `Authorization: Bearer $FNDECK_DATA_TOKEN` 即可持久化数据，天然支持 K3s 多副本并发：

- **KV 键值操作（适合配置、缓存、计数器、排行榜草稿）**：
  - `GET /data/v1/kv/{key}` — 读取单个键
  - `PUT /data/v1/kv/{key}` — 写入 JSON 值（支持可选 `ttl_seconds` 自动过期）
  - `DELETE /data/v1/kv/{key}` — 删除键
  - `GET /data/v1/kv?prefix=xxx&limit=50` — 按前缀列举
- **轻量集合/表操作（适合留言板、存档、表单记录）**：
  - `POST /data/v1/collections/{col}/items` — 插入一条 JSON 文档（自动生成 `id`、`created_at`、`updated_at`）
  - `GET /data/v1/collections/{col}/items?limit=20&offset=0&order=desc` — 分页查询（支持简单字段等值筛选）
  - `PATCH /data/v1/collections/{col}/items/{id}` — 更新文档
  - `DELETE /data/v1/collections/{col}/items/{id}` — 删除文档

### 4.2 进阶档：自动分配独立 PostgreSQL Schema
- 当应用开启 `enable_postgres: true` 时，Hub 在托管 PostgreSQL 实例中自动执行：
  1. 创建隔离 Schema：`app_<workspace_id>_<app_id>`。
  2. 创建受限数据库账号并仅授予该 Schema 的读写建表权限（撤销 `PUBLIC` Schema 写入权限）。
  3. 生成标准连接串注入容器环境变量 `DATABASE_URL`（并建议在连接串中限制单副本连接池参数）。

---

## 5. 面向 AI 的 MCP 协议契约

Hub 直接暴露标准 MCP 端点（支持 **Streamable HTTP / SSE**，通过 PAT 鉴权；同时 CLI 提供 `fndeckctl mcp stdio` 桥接本地 Stdio 模式）。

### 5.1 10 个核心工具定义

| 工具名 | 必填参数 | 可选参数 | 返回关键字段 |
| :--- | :--- | :--- | :--- |
| `list_nodes` | 无 | `workspace` | 有权使用的节点池列表、驱动类型、在线节点数、剩余配额 |
| `create_app` | `name`, `mode`(`code`/`image`), `pool` | `runtime`(`node`/`python`), `auth_mode`(`public`/`token`), `enable_postgres`, `min_scale`, `max_scale` | `app_id`, `url`, `data_enabled`, `postgres_enabled` |
| `list_apps` | 无 | `workspace` | 应用摘要列表（`name`, `url`, `status`, `replicas`, `pool`） |
| `delete_app` | `app` | `keep_data`(默认 `false`) | 删除结果确认 |
| `deploy_code` | `app`, `files`(文件路径→内容映射) | `dependencies`(依赖清单), `entry`, `note` | `release_id`, `status`, `url`, `deps_cache_hit`, `build_logs`（源码直接兼容 Cloudflare Workers / Vercel / AWS Lambda / 阿里云 FC / 腾讯云 SCF / FastAPI / Flask 等主流标准） |
| `deploy_image` | `app`, `image` | `port`(默认 `8080`), `command`, `note` | `release_id`, `status`, `url` |
| `rollback_app` | `app` | `release_id`(不填则回退上一版) | `active_release_id`, `status` |
| `set_env` | `app`, `vars`(键值对；值为 `null` 表示删除) | 无 | 已生效的键名列表（不回显密文值） |
| `query_kv` | `app`, `action`(`list`/`get`/`set`/`delete`) | `key`, `prefix`, `value` | 对应 KV 结果（方便 AI 联调验证持久化是否生效） |
| `get_logs` | `app` | `lines`(默认 `100`), `type`(`runtime`/`build`) | 按时间排序的日志文本（已自动脱敏环境变量值） |

### 5.2 AI 典型端到端调用流（“单机秒变联网”闭环）
1. AI 调用 `list_nodes` → 选中可用节点池（如 `public-k3s` 或 `private-nas`）。
2. AI 调用 `create_app(name="score-board", mode="code", runtime="node", pool="public-k3s")` → 立刻拿到公网地址 `https://score-board.me.fn.example.com`。
3. AI 调用 `deploy_code` 提交 40 行后端接口代码（内部通过 `FNDECK_DATA_URL` 存取排行榜）。
4. AI 直接请求公网地址自测；若接口报错，调用 `get_logs` 拿到报错堆栈 → 修复代码再次 `deploy_code` → 调用 `query_kv` 核验数据落库 → 把可用接口地址嵌入前端单机项目完成交付。
