# fndeck 计费与商业化设计规范（按量计费 + 包月套餐）

> 文档状态：一期按量计费底座（M8）与二期**应用级包月套餐**（迁移 `000010`~`000014` 及 `000022` PG 直连门禁与原生增量计量，共 10 档覆盖 0～29999 元/月）均已落地；第三方在线支付渠道留档预留  
> 实施策略：平台**不提供无套餐纯按量模式**，所有应用必须在网站端创建并绑定具体包月套餐（存量未选应用默认归属「免费版」）；各应用独立抵扣自身套餐额度（容量与月度配额均归套餐管控），用户可按应用自由开关「套餐用超后自动转按量计费」（关闭则超额 429 拦截，开启则超额按量扣减所属个人账户余额）。**系统防刷保护**与计费彻底解耦，集中在超管「系统管理」页配置「平台全局总上限 + 统一单用户上限」两级极简高频防刷阈值。

---

## 1. 核心原则与结算边界

1. **结算主体（个人账号结算）**：
   - 所有资源消耗按应用归属的工作空间所有者 **`workspaces.owner_user_id`** 归集至对应个人账号。
   - 个人空间自然由本人结算；团队协作空间内成员部署与运行的应用，统一汇总至空间所有者个人账单，职责边界唯一清晰。
2. **金额精度（微元整数存储）**：
   - 数据库、账本与计费引擎统一使用 **`BIGINT` 微元（`1 元 = 1,000,000 微元`）** 表示金额，杜绝 `0.000110592 元/GBs` 等小额单价在浮点运算中出现精度漂移。
   - 界面展示按需格式化（单价保留 6~9 位小数，账单汇总保留 2~4 位小数）。
3. **单价热配置与零成本兼容**：
   - 所有计费项单价通过 `system_settings`（加密/热加载动态配置）实时生效；**任意计费项单价设为 `0` 即代表当前免费**，无需修改代码。
   - 支持按**节点池**配置费率倍率 `billing_multiplier`（例如：免费体验池 `0.0`、标准池 `1.0`、高配弹性池或未来 GPU 池 `2.0`）。
4. **“先计费、后充值”的平滑演进**：
   - 一期不接入第三方支付渠道，通过**不可变资金流水账本（`billing_ledger`）+ 超管手工加款/发放体验金/调账 + 信用额度**跑通完整计量、出账与扣费闭环。
   - 二期接入第三方在线支付渠道或兑换码时，仅需向同一张 `billing_ledger` 写入“充值入账”流水，零结构重构。

---

## 2. 一期落地：按量计费项与计量公式（云函数 + 常驻保活 + 内置数据层）

无请求、无常驻实例且无存储占用时，费用为 `0`。一期完整覆盖 **云函数（4 项）+ 内置数据层（3 项）**，共 7 项按量指标：

### 2.1 云函数计算域（6 项 · vCPU·秒 + 内存 GB·秒双维度）

| 计费细项 | 指标键名 | 计量单位 | 计算公式与采集口径 | 默认参考单价（可配置） |
| :--- | :--- | :--- | :--- | :--- |
| **CPU 使用量** | `fn_vcpu_sec` | `vCPU·秒 (vCPUs)` | `有效活跃副本数 × 应用配置 CPU 核数(vCPU) × 容器实际活跃并集时长(秒)`（精确到毫秒，最低 1ms）。同应用并发多条 HTTP / WebSocket / SSE 连接共享同一容器时严格并发去重、只计 1 份时长；冷启动唤醒等待不计入；后台每 30 秒切片入账并按整点边界精确拆分 | `0.000048 元 / vCPUs`（`48` 微元） |
| **内存使用量** | `fn_gbs` | `GB·秒 (GBs)` | `有效活跃副本数 × 应用配置内存(GB) × 容器实际活跃并集时长(秒)`（精确到毫秒，最低 1ms）。与 CPU 使用量共享同一套同应用并发去重、冷启动剔除与跨整点切片引擎 | `0.000016 元 / GBs`（`16` 微元） |
| **调用次数** | `fn_invocations` | `次`（展示/定价按万次） | 网关成功转发至应用的 HTTP/WebSocket 请求 + Cron 定时触发次数；被网关 `401/429/402` 拦截的请求不计费 | `0.0133 元 / 万次` |
| **出网流量** | `fn_egress_bytes` | `字节`（定价按 GB） | 网关写回客户端的响应体字节数（1 GB = `1024³` 字节）；隧道转发与 K3s 直连 Ingress 统一计数，跨 Hub 副本转发按 `X-Fndeck-Peer-Hop` 严格去重 | `0.80 元 / GB` |
| **常驻保活 CPU** | `fn_idle_vcpu_sec` | `vCPU·秒 (vCPUs)` | 仅针对开启 `min_scale ≥ 1` 的在线常驻应用：后台每分钟巡检累加 `min_scale × 配置 CPU 核数 × 60 秒`；按需休眠模式（`min_scale = 0`）恒为 `0` | `0.000005 元 / vCPUs`（约活跃价 1/10，可调） |
| **常驻保活内存** | `fn_idle_gbs` | `GB·秒 (GBs)` | 仅针对开启 `min_scale ≥ 1` 的在线常驻应用：后台每分钟巡检累加 `min_scale × 配置内存(GB) × 60 秒`；按需休眠模式（`min_scale = 0`）恒为 `0` | `0.000002 元 / GBs`（约活跃价 1/8，可调） |

> **可选保底规则（默认关闭）**：定价配置中预留 `min_hourly_gbs` 参数（**默认值 `0`，不收最低保底**）。若未来平台需抑制低频碎片化冷启动成本，超管可手动设置单应用单小时有调用时的最低保底 GBs（如 `90`）。

### 2.2 内置数据层域（3 项）

覆盖 `fndeck` 内置的 **KV（Redis / PG）**、**轻量集合（Collections）** 与 **进阶独立 PostgreSQL Schema**：

| 计费细项 | 指标键名 | 计量单位 | 计算公式与采集口径 | 默认参考单价（可配置） |
| :--- | :--- | :--- | :--- | :--- |
| **存储容量** | `db_storage_gb_day` | `GB·天` | 每小时采样各应用实际存储占用（PG Schema 通过 `pg_total_relation_size` 精准统计；KV 与 Collections 按键值/JSONB 字节汇总），按小时折算 `GB·小时 / 24` 计费 | `0.07 元 / GB·天` |
| **读操作使用量** | `db_ru` | `RU`（定价按万 RU） | 每次经 `/data/v1/kv`（GET/LIST）、`/data/v1/collections`（GET）、`/data/v1/sql`（只读/查询返回）读取时：`RU = ceil(响应数据量 KB / 4)`，不足 4KB 计 1 RU | `0.015 元 / 万 RU` |
| **写操作使用量** | `db_wu` | `WU`（定价按万 WU） | 每次经 `/data/v1/kv`（PUT/DELETE）、`/data/v1/collections`（POST/PATCH/DELETE）、`/data/v1/sql`（写语句/批处理）写入时：`WU = ceil(写入数据量 KB / 1)`，不足 1KB 计 1 WU | `0.05 元 / 万 WU` |

> **工程计量边界与 PG 直连计费闭环（迁移 `000022`）**：
> - 管理台调试（如管理员排查数据）默认不计入或标记为管理操作，避免误扣用户费用。
> - **套餐级直连门禁（`billing_plans.allow_pg_direct`）**：免费版套餐默认关闭 PG 直连（发版不注入 `DATABASE_URL` 且 Docker 防火墙不放行 PG 节点端口，统一走 `/data/v1/sql` 代理）；付费套餐默认开启（超管可在套餐模板中随时热开关）。
> - **PG 原生增量计量（防直连白嫖、防双重计费）**：Hub 后台每分钟（经分布式锁防重）查询各独立 PG Schema 的原生统计视图 `pg_stat_user_tables`（含主库与独立只读从库），按行增量折算 RU/WU（每 100 行表/索引读 = 1 RU，每 10 行增/改/删 = 1 WU，首次采样仅建基线不追计存量，自动兼容 PG 重启或 `pg_stat_reset` 计数回退），同时扣除本周期已通过 `/data/v1/sql*` HTTP 代理计过的 RU/WU 后计入账单、套餐额度与 OTLP 费用去向明细（`pg_direct_sync`）。
> - **欠费与超限自动封号/解锁**：强制欠费模式触发欠费、管理员冻结账户、触发防刷日数据总量上限，或关闭「超额转按量」且套餐 DB 容量/日 RU/日 WU 耗尽时，系统自动对目标应用专属角色执行 `ALTER ROLE <role> NOLOGIN` + `pg_terminate_backend` 踢断存量直连（跨池数据迁移冻结期自动跳过不干涉）；当管理员补足额度、解冻、升级套餐、开启超额按量或次日零点额度重置后，自动恢复 `ALTER ROLE <role> LOGIN` 无感解锁。
> - 容器内部主动发起的第三方外网出站流量在混合 Docker/K3s 环境下不强行劫持统计，出网流量严格以 Hub 网关响应出流量为准，口径透明可对账。

---

## 3. 独立系统防刷保护机制（系统管理配置，与计费解耦）

为防止死循环、CC 并发洪峰或外部恶意刷接口打垮服务器与带宽，平台在「系统管理 → 防刷保护」提供与计费开关完全解耦的两级防刷保护（`system_settings` 键 `anti_abuse`，加密存库 + 集群广播热生效）：

### 3.1 两级作用域与 5 项极简高频指标
不涉及静态存储容量（数据库/云存储/静态托管容量、集合/索引数均归应用套餐管控），仅设两套统一阈值（`0` 表示不限制）：
- **平台全局总上限（`global`）**：全站所有用户与全部应用合并统计，兜底保护服务器与出口带宽；
- **单用户统一上限（`per_user`）**：单个账号名下全部应用合并统计，防止单用户异常拖垮全局。

| 防刷维度 | 字段名 | 重置周期 | 拦截范围（HTTP 429） |
| :--- | :--- | :--- | :--- |
| **每秒最大请求数** | `max_qps` | 每秒窗口（Redis `INCR`+2s 过期） | 拦截网关/数据/文件高频入口请求 |
| **每日最大请求次数** | `max_daily_requests` | 每日 00:00 自动重置 | 拦截函数调用、静态访问与云存储读写请求 |
| **每日最大总出网流量（MB）** | `max_daily_egress_mb` | 每日 00:00 自动重置 | 函数 + 云存储 + 静态托管合计出网超限后拦截出口流量请求 |
| **每日最大云函数算力（GBs）** | `max_daily_fn_gbs` | 每日 00:00 自动重置 | 拦截云函数调用（防死循环/长耗时任务占满算力） |
| **每日最大数据读写量（RU+WU）** | `max_daily_data_ops` | 每日 00:00 自动重置 | 仅拦截 KV / 集合 / SQL 读写请求，不影响静态页面 |

### 3.2 检测顺序与独立性说明
- 入口执行顺序：**① 系统防刷保护（全局总上限 → 单用户统一上限，`429`）→ ② 账户欠费拦截（`enforce` 模式 `402`）→ ③ 应用套餐额度检查（关闭超额转按量时 `429`）**。
- 即使关闭平台计费总开关，只要防刷总开关开启，系统仍独立计数并执行熔断保护；超限返回统一结构化错误码 `ANTI_ABUSE_GLOBAL:*` / `ANTI_ABUSE_USER:*`。

---

## 4. 计量采集、每小时结算与欠费策略

### 4.1 采集与出账全链路
```text
[网关代理 / K3s直连 / Cron / 数据层代理]
        │  异步上报（不阻塞请求，微秒级开销）
        ▼
[计量缓冲层：Redis 小时分桶 + 日分桶（无 Redis 降级进程内存缓冲）]
        │
        ├── 实时支撑：每日资源上限拦截 & 控制台“当前小时实时预估”
        │
        ▼  每小时整点后 1 分钟（Redis 分布式锁防多副本重复出账）
[小时结算任务（Billing Settler）]
        ├── 1. 拉取上一小时分应用用量 + 存储容量采样值 + 常驻保活量
        ├── 2. 匹配节点池倍率与当前生效单价，计算各分项费用（微元）
        ├── 3. 事务落库：写入 billing_usage_hourly（幂等唯一键防重）
        ├── 4. 写入 billing_ledger（扣费流水）并原子扣减 user_billing_accounts
        └── 5. 检查欠费状态：必要时更新账号冻结标记并触发常驻应用休眠
```

### 4.2 欠费处理策略（可动态切换）
系统提供全局配置 `billing.enforce_mode`，支持两种模式热切换：

| 模式 | 行为说明 | 适用阶段 |
| :--- | :--- | :--- |
| **`record_only`（纯记账模式，一期默认）** | 完整计量、每小时出账、扣减余额（允许扣为负数）、展示全部账单与流水，但**不因余额不足拦截业务请求**；“每日资源上限”仍可独立生效防刷。 | 无充值阶段的内部试跑、真实成本摸底与定价校准 |
| **`enforce`（强制欠费拦截模式）** | 当个人账号 `balance_micro + free_credit_micro + credit_limit_micro ≤ 0` 时：账号标记为 `overdue`（欠费）；网关直接返回 `402 Payment Required`；后台自动把该账号名下 `min_scale ≥ 1` 的常驻应用降级休眠（`min_scale=0`），**保留数据与配置不自动删除**；加款/充值使可用额度 `> 0` 后秒级自动恢复访问。 | 正式对外商业化运营 |

> **扣款优先顺序**：`free_credit_micro`（赠送体验金/优惠额度） → `balance_micro`（正式余额，可透支至 `-credit_limit_micro`）。

---

## 5. 数据库表结构设计（PostgreSQL，规划迁移 `000004`）

严格遵循 GoFrame v2 规范（`snake_case`、自动时间字段 `created_at`/`updated_at`/`deleted_at`、中文 `COMMENT`、由 `gf gen dao` 生成代码）。

### 5.1 一期核心表（4 张）

#### 1. `user_billing_accounts`（用户个人计费账户表）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 主键 ID |
| `user_id` | `BIGINT` | NOT NULL, FK -> `users.id` | 关联个人用户 ID（全局唯一） |
| `balance_micro` | `BIGINT` | NOT NULL DEFAULT 0 | 正式可用余额（微元，1元=1,000,000微元，可为负表示欠费） |
| `free_credit_micro` | `BIGINT` | NOT NULL DEFAULT 0 | 赠送体验金/免费额度（微元，优先抵扣） |
| `credit_limit_micro` | `BIGINT` | NOT NULL DEFAULT 0 | 允许透支信用额度（微元） |
| `total_consumed_micro` | `BIGINT` | NOT NULL DEFAULT 0 | 历史累计消费总额（微元） |
| `status` | `VARCHAR(32)` | NOT NULL DEFAULT 'active' | 账户状态：`active`（正常）/ `overdue`（欠费停服）/ `frozen`（人工冻结） |
| `overdue_since` | `TIMESTAMPTZ` | NULL | 首次进入欠费状态的时间（用于宽限期计算） |
| `created_at` / `updated_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新时间 |

- **索引**：`UNIQUE(user_id)`、`INDEX(status)`。

#### 2. `billing_daily_limits`（按量计费每日资源上限表）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 主键 ID |
| `user_id` | `BIGINT` | NOT NULL, FK -> `users.id` | 所属个人用户 ID |
| `app_id` | `BIGINT` | NOT NULL DEFAULT 0 | 目标应用 ID（`0` 表示个人账号级全局上限） |
| `max_daily_gbs` | `DOUBLE PRECISION` | NOT NULL DEFAULT 0 | 云函数每日最大资源使用量（GBs，0 表示不限） |
| `max_daily_invocations` | `BIGINT` | NOT NULL DEFAULT 0 | 云函数每日最大调用次数（0 表示不限） |
| `max_daily_egress_mb` | `BIGINT` | NOT NULL DEFAULT 0 | 云函数每日最大出网流量（MB，0 表示不限） |
| `max_daily_ru` | `BIGINT` | NOT NULL DEFAULT 0 | 数据库每日最大读操作量（RU，0 表示不限） |
| `max_daily_wu` | `BIGINT` | NOT NULL DEFAULT 0 | 数据库每日最大写操作量（WU，0 表示不限） |
| `max_storage_mb` | `BIGINT` | NOT NULL DEFAULT 0 | 数据库最大累计存储容量（MB，0 表示不限） |
| `enabled` | `BOOLEAN` | NOT NULL DEFAULT TRUE | 是否启用上限拦截 |
| `created_at` / `updated_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新时间 |

- **索引**：`UNIQUE(user_id, app_id)`。

#### 3. `billing_usage_hourly`（小时级用量与账单明细表）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 主键 ID |
| `hour_bucket` | `TIMESTAMPTZ` | NOT NULL | 整点小时槽位（如 `2026-12-20 15:00:00+08`） |
| `user_id` | `BIGINT` | NOT NULL | 结算个人用户 ID（`workspace.owner_user_id`） |
| `workspace_id` | `BIGINT` | NOT NULL | 所属工作空间 ID |
| `app_id` | `BIGINT` | NOT NULL | 应用 ID |
| `pool_id` | `BIGINT` | NOT NULL DEFAULT 0 | 节点池 ID（记录结算时所在池） |
| `pool_multiplier` | `DOUBLE PRECISION` | NOT NULL DEFAULT 1.0 | 结算时节点池费率倍率快照 |
| `fn_invocations` | `BIGINT` | NOT NULL DEFAULT 0 | 云函数调用次数 |
| `fn_vcpu_sec` | `DOUBLE PRECISION` | NOT NULL DEFAULT 0 | 云函数活跃 CPU 使用量（vCPUs，迁移 `000013` 新增） |
| `fn_idle_vcpu_sec` | `DOUBLE PRECISION` | NOT NULL DEFAULT 0 | 云函数常驻保活 CPU 使用量（vCPUs，迁移 `000013` 新增） |
| `fn_gbs` | `DOUBLE PRECISION` | NOT NULL DEFAULT 0 | 云函数活跃内存使用量（GBs） |
| `fn_idle_gbs` | `DOUBLE PRECISION` | NOT NULL DEFAULT 0 | 云函数常驻保活内存使用量（GBs） |
| `fn_egress_bytes` | `BIGINT` | NOT NULL DEFAULT 0 | 云函数出网流量（字节） |
| `db_storage_bytes` | `BIGINT` | NOT NULL DEFAULT 0 | 本小时采样的数据层存储占用均值（字节） |
| `db_ru` | `BIGINT` | NOT NULL DEFAULT 0 | 数据层读操作量（RU） |
| `db_wu` | `BIGINT` | NOT NULL DEFAULT 0 | 数据层写操作量（WU） |
| `cost_fn_micro` | `BIGINT` | NOT NULL DEFAULT 0 | 云函数部分应付费用（微元） |
| `cost_db_micro` | `BIGINT` | NOT NULL DEFAULT 0 | 数据层部分应付费用（微元） |
| `cost_total_micro` | `BIGINT` | NOT NULL DEFAULT 0 | 本小时总应付费用（微元） |
| `pricing_snapshot_json` | `JSONB` | NOT NULL DEFAULT '{}' | 结算时生效单价快照（便于历史对账） |
| `settled_at` | `TIMESTAMPTZ` | NOT NULL | 出账结算时间 |
| `created_at` / `updated_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新时间 |

- **索引**：`UNIQUE(hour_bucket, app_id)`（保证幂等防重出账）、`INDEX(user_id, hour_bucket DESC)`、`INDEX(workspace_id, hour_bucket DESC)`。

#### 4. `billing_ledger`（不可变资金与调账流水表）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 主键 ID |
| `user_id` | `BIGINT` | NOT NULL | 个人用户 ID |
| `entry_type` | `VARCHAR(32)` | NOT NULL | 流水类型：`usage_charge`（按量扣费）/ `admin_adjust`（人工调账）/ `grant_credit`（发放体验金）/ `recharge`（二期充值）/ `plan_purchase`（二期购套餐）/ `plan_refund`（二期退费） |
| `amount_micro` | `BIGINT` | NOT NULL | 变动金额（微元，正数为入账，负数为扣费） |
| `free_credit_delta_micro` | `BIGINT` | NOT NULL DEFAULT 0 | 体验金变动额（微元） |
| `balance_after_micro` | `BIGINT` | NOT NULL | 变动后正式余额快照（微元） |
| `free_credit_after_micro` | `BIGINT` | NOT NULL DEFAULT 0 | 变动后体验金快照（微元） |
| `ref_key` | `VARCHAR(128)` | NOT NULL | 幂等业务关联键（如 `hourly:2026122015:u12`、订单号） |
| `operator_user_id` | `BIGINT` | NOT NULL DEFAULT 0 | 操作人用户 ID（系统自动出账为 `0`） |
| `remark` | `VARCHAR(255)` | NOT NULL DEFAULT '' | 中文摘要说明 |
| `created_at` | `TIMESTAMPTZ` | 标准字段 | 入账时间（只追加、禁止修改删除） |

- **索引**：`UNIQUE(ref_key)`（防重复入账/扣费）、`INDEX(user_id, id DESC)`。

### 5.2 二期预留表（暂不创建，待启用包月套餐与充值时新增）
- `billing_plans`：包月/包年套餐模板（套餐编码、月价、包含的各项月度/每日资源额度、关联用户组/节点池策略）。
- `user_subscriptions`：用户当前生效套餐、起止时间、周期内已用抵扣额度、是否开启“超限转按量”、自动续费标记。
- `billing_orders`：充值与购买订单表（订单号、支付渠道、第三方交易号、金额、状态、回调原文与幂等状态）。

---

## 6. 一期 REST API 与控制台交互规划

### 6.1 个人计费与账单接口（所有已登录用户，仅查本人）
| 方法 | 路径 | 说明 |
| :--- | :--- | :--- |
| `GET` | `/api/v1/billing/account` | 查看本人余额、体验金、信用额度、账号状态、本月已出账 + 当前小时实时预估费用 |
| `GET` | `/api/v1/billing/usage` | 按时间范围与粒度（`hour` / `day` / `month`）查询汇总趋势与按应用拆解的用量/费用明细 |
| `GET` | `/api/v1/billing/ledger` | 分页查询本人资金与扣费流水 |
| `GET` | `/api/v1/billing/limits` | 查询本人全局及各应用的每日资源上限与今日已用进度 |
| `PUT` | `/api/v1/billing/limits` | 新增或更新本人账号级/指定应用的每日资源上限（实时生效） |

### 6.2 平台超管计费管理接口（`super_admin`）
| 方法 | 路径 | 说明 |
| :--- | :--- | :--- |
| `GET` / `PUT` | `/api/v1/admin/billing/config` | 读取/热保存计费总开关、欠费拦截模式（`record_only`/`enforce`）、各项默认单价、新用户初始体验金、节点池费率倍率 |
| `GET` | `/api/v1/admin/billing/overview` | 全平台按日/按月消费总览、Top 消费用户与应用、当前欠费用户数 |
| `GET` | `/api/v1/admin/billing/accounts` | 列出所有用户计费账户（余额、消费额、状态） |
| `POST` | `/api/v1/admin/billing/accounts/{userId}/adjust` | 给指定用户人工加款/扣款/发放体验金/调整信用额度（强记 `billing_ledger` 与审计日志） |
| `POST` | `/api/v1/admin/billing/settle-now` | 手动触发一次指定小时或上一小时结算（方便运维排查与验证） |

---

## 7. 二期远期规划：包月套餐、超限按量与充值体系（设计留档，暂不实施）

当平台从内部/小规模试跑演进至公开商业化时，直接在一期按量底座上叠加以下能力：

### 7.1 分层包月套餐模型（阶梯配额设计）

| 套餐档位 | 建议月价（参考） | 云函数 GBs/月 | 调用次数/月 | 出网流量/月 | 数据库容量 | 读操作 RU/天 | 写操作 WU/天 | 附加权益 |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| **免费版（Free）** | `0 元` | `1,000` | `1.5 万` | `1 GB` | `0.5 GB` | `0.05 万` | `0.03 万` | 仅限 `min_scale=0`、基础公共节点池 |
| **基础版（Starter）** | `9 元` | `1 万` | `15 万` | `2 GB` | `2 GB` | `5 万` | `3 万` | 支持独立 PG Schema、自定义域名 |
| **标准版（Pro）** | `29 元` | `20 万` | `300 万` | `20 GB` | `5 GB` | `25 万` | `15 万` | 解锁高弹性 K3s 池、支持少量常驻实例 |
| **团队/专业版（Team）** | `99 元` | `60 万` | `800 万` | `60 GB` | `15 GB` | `80 万` | `50 万` | 高并发配额、多成员协作、更多 Cron |
| **企业版（Enterprise）** | `299 元+` | `200 万+` | `3000 万+` | `200 GB+` | `50 GB+` | `200 万+` | `150 万+` | 专属节点池、自定义镜像白名单、优先 SLA |

*(注：以上数值与价格均为后台 `billing_plans` 可配置初始模板，并非写死代码。)*

### 7.2 套餐与按量计费的协同规则
1. **抵扣顺序**：每小时结算时，若用户持有生效套餐，先从套餐当月/当日剩余额度中免费抵扣；未超额部分应付费用为 `0`。
2. **超限策略（由用户开关控制）**：
   - **开启「超限转按量」**：超出套餐的部分自动按一期按量单价计费，从个人账户余额扣除，服务永不中断。
   - **关闭「超限转按量」**：单项资源超套餐额度后自动触发对应停用/限流，防止意外花钱，下个周期自动恢复或升配恢复。
3. **变配与退费规则**：
   - **升级与降级**：每个应用均支持在任意公开启用套餐档位之间随时升级与降级（包含高档付费直降低档付费、或直降/退订切回免费版）；变配后立即开启新 30 天周期，原套餐未到期已付金额按剩余秒数占比线性折算残值，多退（差额自动退还至个人 `balance_micro` 并记 `plan_refund` 流水）少补（优先抵扣 `free_credit_micro` 体验金，再扣 `balance_micro`）。
   - **应用管理列表入口**：在网站端「应用管理」列表及应用详情页可直接查看各应用当前套餐与超额策略，并原地弹窗修改套餐配置（升级、降级、开关「套餐用超后自动转按量计费」）；个人「计费与按量账单」页面仅聚焦余额统计、用量账单明细、防刷资源上限与资金流水，不承担套餐变更管理。
   - **到期与欠费宽限期**：套餐到期或按量欠费停服后，**保留全部应用配置与数据 7 天**；宽限期内续费/充值自动恢复，逾期再进入待释放队列（绝不静默秒删）。
4. **充值与支付渠道抽象**：
   - 统一抽象 `PaymentProvider` 接口：支持 **兑换码/卡密**（零审核快速收款）、**主流第三方在线支付渠道**及**国际银行卡支付渠道**按需插件化接入。
   - 支付成功回调通过 `billing_orders` 幂等锁写入 `billing_ledger`（`entry_type = recharge`）并原子增加 `balance_micro`，若账户此前处于 `overdue` 且余额恢复正数，立即自动解除停服。
5. **未来新资源计费扩展位**：
   - 若后续上线 **应用云存储（对象存储桶）**、**前端静态网页托管**、**异步队列** 或 **GPU 按秒算力池**，仅需在 `billing_usage_hourly` 与单价配置中追加对应指标字段，复用全部账本、每日上限与套餐抵扣逻辑。
