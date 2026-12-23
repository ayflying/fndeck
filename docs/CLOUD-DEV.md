# fndeck 云开发核心扩展规范（云存储 + 前端静态托管 + 主动告警通知）

> 文档状态：M9 已实现并完成端到端真库集成测试  
> 目标：在既有云函数、内置数据层与按量计费底座之上，补齐应用级云存储、前端静态网页托管（支持纯静态与函数同域一体）以及监控/计费主动告警通知，形成完整的自托管云开发闭环。

---

## 1. 应用级云存储（App File Storage）

### 1.1 能力定位与存储隔离
- 为每个应用提供独立的业务文件存储命名空间，用于存放图片、表单附件、导出的文档或生成式媒体产物。
- 底层统一复用平台既有 `ArtifactStore` 抽象（配置 S3 兼容对象存储时直连对象存储，未配置时透明降级至 Hub 本地持久化卷），对象键严格隔离为：`files/app_<app_id>/<normalized_path>`，入口强制过滤 `..`、空段与非法控制字符，杜绝目录穿越与跨应用串读。
- 文件元数据持久化在 PostgreSQL `app_files` 表中，支持毫秒级前缀列举、精确统计应用总存储占用（自动并入 [BILLING.md](BILLING.md) 的 `db_storage_bytes` 计费采样）、删除应用时自动联动清理全部对象文件。

### 1.2 三类访问入口
1. **运行期数据接口（`/data/v1/files`，使用 `FNDECK_DATA_TOKEN` 鉴权）**：
   - `GET /data/v1/files?prefix=&limit=100` — 按前缀列举应用内文件。
   - `PUT /data/v1/files?path=images/a.png&public=false&content_type=...` — 上传或覆盖文件（单文件默认上限 50MB，同步校验每日存储容量上限）。
   - `GET /data/v1/files/download?path=images/a.png` — 下载文件内容（响应字节计入读操作/出网计量）。
   - `POST /data/v1/files/sign` — 为私有文件生成短期 HMAC 签名直链（默认有效期 3600 秒，最长 7 天）。
   - `DELETE /data/v1/files?path=images/a.png` — 删除指定文件并释放底层对象。
2. **公开与签名直链入口（`GET /files/{app_id}/{path}`，免登录直出）**：
   - 当文件标记为 `is_public = true` 或携带有效 `expires` + `sig` 签名参数时直接流式返回文件，附带 `Content-Type`、`ETag` 与缓存头，并同步校验所属账号计费欠费/每日出网流量上限。
3. **控制面管理接口**：
   - REST API：`/api/v1/workspaces/{ws}/apps/{app}/files`（列表、上传、切换公开属性、生成签名链接、删除），供 Vue 3 应用详情「云存储」标签页调用。
   - 文本工作台接口：`GET/PUT/POST /api/v1/workspaces/{ws}/apps/{app}/files/text`（读取、覆盖保存、创建 UTF-8 文本）以及 `POST /files/rename`（安全重命名）。
   - 管理台统一文件工作台仅允许文本文件在线编辑；图片只提供预览，压缩包、字体、音视频、WASM 等二进制文件只显示元数据并支持下载，不提供二进制编辑。

---

## 2. 前端静态网页托管（Static Web Hosting）

### 2.1 原生统一托管（零容器纯静态 → 同域混合平滑演进）
- 平台不单独区分 `static` 运行轨道，任意 `code` 或 `image` 轨道应用均原生具备前端静态托管能力：
  1. **未发布后端版本（`active_release_id = 0`）**：
     - 发布静态站点后自动置为 `running` 状态，无需拉起任何业务容器（零容器内存消耗），无在线算力节点时亦可直接托管并分配公网泛域名或自定义独立域名；
     - 网关直接按静态文件解析所有路径，目录自动补 `index.html`，未命中且开启 `spa_fallback = true` 时（无文件扩展名的页面路由）自动回退至根目录 `index.html`，带扩展名的不存在资源直接返回 `404`。
  2. **已发布后端版本（`active_release_id > 0`，前后端同域一体）**：
     - 后续随时发布后端代码或自定义镜像，自动平滑升级为同域混合模式，无需重建应用；
     - `/api` 与 `/api/*` 路径始终透传至后端云函数；非 `/api/*` 路径优先查找已发布的静态文件（命中则由 Hub 直接返回，不唤醒函数容器）；若开启 `spa_fallback = true`，非 `/api/*` 且无文件扩展名的前端单页路由统一回退至根目录 `index.html`，彻底消除前后端跨域问题。

### 2.2 版本化发版与存储结构
- 静态版本记录保存在 `app_static_sites` 表，底层静态文件归档或单文件对象统一落盘至 `ArtifactStore`（路径前缀 `static/app_<app_id>/v<version_no>/<file_path>`）。
- 发版支持两种提交方式：
  - **多文件映射 JSON**：`files: { "index.html": "...", "assets/logo.png": "base64:..." }`（极度契合 AI 通过 MCP 一次性推送前后端代码）。
  - **压缩包上传**：支持上传 `zip` 归档（管理台拖拽上传构建产物 `dist.zip` 自动解压发布，强制限制解压后总文件数与总大小防压缩炸弹）。
- 支持查看历史版本、一键回滚到任意历史静态版本以及清空静态托管。
- 静态资源响应出网流量与有效访问次数自动计入 [BILLING.md](BILLING.md) 计费统计与每日出网流量上限保护。

---

## 3. 监控与计费主动告警通知（Alerting）

### 3.1 通知渠道与订阅事件
- 支持在 `alert_channels` 表按个人账号（`user_id > 0`）或平台超管全局（`user_id = 0`）配置多条 Webhook 通知渠道：
  - 支持通用 JSON 回调（`webhook`）及 Markdown 卡片文本模板（`markdown`），适配各类主流团队协作群机器人与自建告警接收端；
  - 可选自定义 HTTP 请求头（`headers_cipher` 使用 `AES-256-GCM` 加密落盘，接口与日志永不回显明文）；
  - 可配置单规则告警冷却时间（`cooldown_minutes`，默认 15 分钟），避免故障或突发流量期间刷屏轰炸。
- 支持细粒度订阅以下 6 类标准事件：
  1. `billing.overdue` — 个人账户欠费触发停服（级别 `critical`）
  2. `billing.limit_exceeded` — 触发每日资源上限自动拦截（级别 `warning`）
  3. `billing.low_balance` — 个人账户可用额度低于设定预警线（级别 `warning`）
  4. `node.offline` — 计算节点心跳超时离线（级别 `critical`，平台级）
  5. `cron.failed` — 应用定时任务触发执行失败（级别 `warning`）
  6. `app.high_error_rate` — 应用近期网关 5xx 错误率异常升高（级别 `warning`）

### 3.2 投递审计与连通测试
- 每次告警派发结果（成功/失败、HTTP 状态码、错误摘要）统一记录至 `alert_events` 表，供控制台按时间倒序排查。
- 提供 `POST /api/v1/alerts/channels/{id}/test` 接口与前端“发送测试告警”按钮，即时验证 Webhook 地址与鉴权头是否畅通。

---

## 4. 数据库表结构规划（迁移 `000005`）

1. `app_files`：应用云存储文件元数据表（`app_id`, `file_path`, `storage_key`, `content_type`, `size_bytes`, `sha256`, `is_public`, `created_at`, `updated_at`, `deleted_at`）。
2. `app_static_sites`：前端静态网页托管版本表（`app_id`, `version_no`, `storage_prefix`, `file_count`, `total_bytes`, `spa_fallback`, `manifest_json`, `is_active`, `note`, `created_by`, `created_at`, `updated_at`）。
3. `alert_channels`：监控与计费告警渠道配置表（`user_id`, `name`, `channel_type`, `webhook_url`, `headers_cipher`, `events_json`, `low_balance_micro`, `cooldown_minutes`, `enabled`, `created_at`, `updated_at`, `deleted_at`）。
4. `alert_events`：告警触发与投递历史记录表（`user_id`, `channel_id`, `event_type`, `severity`, `title`, `content`, `resource_id`, `delivery_status`, `error_message`, `created_at`）。
