# 全局通用状态语义与视觉设计标准（v1.0）

本文档定义跨页面、跨模块（并可跨项目直接复用）的**统一状态语义体系、7 大色阶令牌、双主题精确色值、动效规范与工程落地约定**。所有表格状态徽章、筛选器、进度条与统计图表均应遵循本标准，严禁在各组件内散写十六进制色值或混用语义色。

---

## 1. 7 大语义色阶与双主题令牌（Design Tokens）

每个状态必须归属以下 7 个语义色阶之一，确保用户在任意列表或图表中**一秒扫色即可判断状态性质**：

| 色阶 (`StatusTone`) | 核心语义 | 浅色模式 (Text / Bg) | 深色模式 (Text / Bg) | CSS 变量 | 图表色 |
| --- | --- | --- | --- | --- | --- |
| **`success`** | 健康、在线、生效、执行成功 | `#087454` / `#e1f7ed` | `#34d399` / `rgba(52, 211, 153, 0.16)` | `--ok` / `--ok-soft` | `var(--ok)` |
| **`info`** | 零容器静态托管、只读直出、轻量常驻 | `#0369a1` / `#e0f2fe` | `#38bdf8` / `rgba(56, 189, 248, 0.16)` | `--info` / `--info-soft` | `var(--info)` |
| **`sleep`** | 低功耗休眠、按需唤醒待机、热备待命 | `#6d28d9` / `#f3e8ff` | `#c084fc` / `rgba(192, 132, 252, 0.16)` | `--sleep` / `--sleep-soft` | `var(--sleep)` |
| **`processing`** | 正常进行中的异步创建、发布、构建、同步 | `#205ed6` / `#eaf1ff` | `#8cbaff` / `#203658` | `--accent` / `--accent-soft` | `var(--accent)` |
| **`warning`** | 需关注的过渡/受限/降级/排队/排水/迁移 | `#995110` / `#fff2d9` | `#fbbf24` / `rgba(251, 191, 36, 0.16)` | `--warn` / `--warn-soft` | `var(--warn)` |
| **`danger`** | 故障、离线、失败、欠费冻结、吊销回退 | `#bb3041` / `#ffeaed` | `#ff929c` / `rgba(248, 113, 113, 0.16)` | `--danger` / `--danger-soft` | `var(--danger)` |
| **`neutral`** | 未发版草稿、已创建、已停止/暂停、归档替换 | `#475569` / `#f2f5fa` | `#cbd5e1` / `#1d2b40` | `--text-secondary` / `--bg-subtle` | `var(--text-muted)` |

### 标准 CSS 变量声明（可直接复制到任意新项目）

```css
:root {
  --accent: #205ed6;
  --accent-soft: #eaf1ff;
  --info: #0369a1;
  --info-soft: #e0f2fe;
  --sleep: #6d28d9;
  --sleep-soft: #f3e8ff;
  --ok: #087454;
  --ok-soft: #e1f7ed;
  --warn: #995110;
  --warn-soft: #fff2d9;
  --danger: #bb3041;
  --danger-soft: #ffeaed;
  --text-secondary: #475569;
  --text-muted: #586b84;
  --bg-subtle: #f2f5fa;
}

html.dark {
  --accent: #8cbaff;
  --accent-soft: #203658;
  --info: #38bdf8;
  --info-soft: rgba(56, 189, 248, 0.16);
  --sleep: #c084fc;
  --sleep-soft: rgba(192, 132, 252, 0.16);
  --ok: #34d399;
  --ok-soft: rgba(52, 211, 153, 0.16);
  --warn: #fbbf24;
  --warn-soft: rgba(251, 191, 36, 0.16);
  --danger: #ff929c;
  --danger-soft: rgba(248, 113, 113, 0.16);
  --text-secondary: #cbd5e1;
  --text-muted: #a1b2cc;
  --bg-subtle: #1d2b40;
}
```

---

## 2. 全局标准状态枚举映射表

后端接口统一返回小写 `snake_case` 英文枚举值，前端统一查 `STATUS_REGISTRY` 获取色阶、中文文案与呼吸动效标记：

### 2.1 `success`（绿色 — 正常生效）
| 枚举值 | 中文文案 | 典型场景 |
| --- | --- | --- |
| `running` | 运行中 | 有活跃容器/进程承接流量的服务 |
| `online` | 在线 | 算力节点、边缘网关、数据节点健康在线 |
| `active` | 生效中 | 当前活跃版本、有效令牌、已生效策略 |
| `enabled` | 已启用 | 开关、定时任务、通知渠道已开启 |
| `succeeded` | 已成功 | 迁移、更新、构建、异步任务成功 |
| `completed` | 已完成 | 批处理/作业全部完成 |
| `passed` | 已通过 | 校验、测试、探活通过 |
| `healthy` | 健康 | 健康检查正常 |
| `ok` | 正常 | 通用健康/成功回执 |
| `sent` | 已送达 | 告警/消息投递成功 |
| `published` | 已发布 | 配置/文档/技能已正式发布 |

### 2.2 `info`（青蓝色 — 静态直出 / 轻量常驻）
| 枚举值 | 中文文案 | 典型场景 |
| --- | --- | --- |
| `static` | 静态托管 | 零容器纯静态网页直出（与有容器的 `running` 明确区分） |
| `readonly` | 只读 | 只读副本或只读模式 |
| `cached` | 已缓存 | 静态资源/依赖层缓存命中 |
| `scheduled` | 调度中 | 已排期等待下一次触发的计划任务 |
| `public` | 公开 | 公开访问策略 |

### 2.3 `sleep`（紫罗兰色 — 休眠待机）
| 枚举值 | 中文文案 | 典型场景 |
| --- | --- | --- |
| `sleeping` | 休眠中 | 0 副本缩容休眠、首包自动冷唤醒 |
| `idle` | 空闲待机 | 空闲资源待命 |
| `standby` | 热备待命 | 备节点/冷备壳待命 |
| `hibernating` | 已挂起 | 长时挂起态 |

### 2.4 `processing`（主题蓝 + 呼吸动效 — 正常异步变更）
| 枚举值 | 中文文案 | 动效 | 典型场景 |
| --- | --- | --- | --- |
| `provisioning` | 创建中 | `animate-pulse` | 算力节点后台创建托管数据节点/容器 |
| `deploying` | 发布中 | `animate-pulse` | 应用代码/镜像发布与滚动替换 |
| `building` | 构建中 | `animate-pulse` | 镜像或产物构建 |
| `building_deps` | 装包中 | `animate-pulse` | 运行时第三方依赖安装 |
| `starting` | 启动中 | `animate-pulse` | 容器/服务冷启动拉起 |
| `updating` | 更新中 | `animate-pulse` | Agent / 网关自更新 |
| `syncing` | 同步中 | `animate-pulse` | 数据库主从同步 / 快照同步 |
| `scaling` | 扩缩容中 | `animate-pulse` | 副本数动态调整 |
| `initializing` | 初始化中 | `animate-pulse` | 首次初始化 Schema / 集群握手 |
| `restarting` | 重启中 | `animate-pulse` | 容器平滑重启 |

### 2.5 `warning`（琥珀橙黄 — 需关注过渡 / 受限 / 降级）
| 枚举值 | 中文文案 | 动效 | 典型场景 |
| --- | --- | --- | --- |
| `pending` | 等待中 | 静 | 待审核 / 待调度 |
| `queued` | 排队中 | 静 | 进入并发限流或异步队列 |
| `migrating` | 迁移中 | `animate-pulse` | 跨节点池迁移（涉及数据冻结与切流） |
| `draining` | 排水中 | `animate-pulse` | 节点停止接收新流量、排空长连接 |
| `stopping` | 停止中 | `animate-pulse` | 优雅停机宽限期 |
| `retrying` | 重试中 | `animate-pulse` | 失败退避重试 |
| `degraded` | 已降级 | 静 | 局部副本异常但主链路仍可服务 |
| `partial` | 部分成功 | 静 | 多节点批量操作部分节点失败 |
| `expiring` | 即将过期 | 静 | 证书、令牌、套餐临近到期 |
| `whitelist` | 白名单 | 静 | 白名单限定可见 |

### 2.6 `danger`（红色 — 故障 / 阻断 / 致命）
| 枚举值 | 中文文案 | 典型场景 |
| --- | --- | --- |
| `error` | 异常 | 运行期异常、健康检查持续失败 |
| `failed` | 失败 | 发布、创建、迁移、投递失败 |
| `offline` | 离线 | 节点隧道断线、数据库不可达 |
| `unhealthy` | 不健康 | 探针失败、容器反复重启 |
| `crashed` | 已崩溃 | 进程异常退出 / OOMKilled |
| `timeout` | 已超时 | 任务或探测超时中止 |
| `frozen` | 已冻结 | 账户欠费或风控冻结 |
| `overdue` | 已欠费 | 账单逾期 |
| `revoked` | 已吊销 | 访问令牌已被吊销 |
| `rolled_back` | 已自动回退 | 变更失败触发自动回滚 |
| `banned` | 已封禁 | IP/账号已被安全拦截 |
| `rejected` | 已拒绝 | 审批或校验被驳回 |

### 2.7 `neutral`（中性石板灰 — 未激活 / 草稿 / 历史归档）
| 枚举值 | 中文文案 | 典型场景 |
| --- | --- | --- |
| `created` | 已创建 | 应用刚建好、尚未发布任何版本（绝不与休眠/警告混色） |
| `draft` | 草稿 | 未提交草稿 |
| `stopped` | 已停止 | 手动停止的服务或容器 |
| `paused` | 已暂停 | 定时任务/同步任务手动暂停 |
| `disabled` | 未启用 | 功能或能力未开启 |
| `inactive` | 未激活 | 未启用/未生效 |
| `archived` | 已归档 | 历史归档记录 |
| `superseded` | 已替换 | 已被新版本取代的历史 Release |
| `cancelled` | 已取消 | 用户手动取消的任务 |
| `skipped` | 已跳过 | 满足跳过条件的步骤 |
| `unknown` | 未知 | 未登记或未知状态默认回落 |

---

## 3. 设计红线与复用约束

1. **禁止同色混义**：
   - `created`（灰）≠ `sleeping`（紫）≠ `pending`（橙）；
   - `static`（青蓝）≠ `running`（绿）；
   - `processing`（正向异步变更，蓝+呼吸点）≠ `warning`（风险性排水/迁移/降级，橙）。
2. **单一真相源**：
   - `fndeck` 前端统一维护于 `web/src/utils/statusStandard.ts` 与 `web/src/style.css`；
   - 徽章组件 `StatusBadge.vue` 与 ECharts 分布图 `DistributionPanel.vue` 均通过 `resolveStatusMeta(value)` 消费，严禁在页面或图表中自行硬编码十六进制色值。
3. **动效节制**：
   - 仅 `animated: true` 的活跃过渡状态启用状态圆点 `animate-pulse` 呼吸动画，全部稳态保持静止。
4. **向后兼容回落**：
   - 未登记的未知状态自动回落到 `neutral`（石板灰）并原样展示原始值，保证新状态上线时不崩不花。
