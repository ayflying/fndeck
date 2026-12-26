# fndeck 主数据库表结构设计（PostgreSQL）

> 文档状态：已迁移至 `000016` 并落地生产（涵盖核心元数据、边缘网关、跨节点多实例部署、四层 TCP/UDP 端口池、用户数据资源池、跨池迁移、计费与云开发全量表结构）  
> 数据库：PostgreSQL 16+（优先）+ Redis / Valkey（KV 推荐后端，未配置时降级回 PG）  
> 迁移工具：`golang-migrate`（脚本目录：`server/manifest/migrations/`）

---

## 1. 全局设计约定

1. **统一命名**：全部表名与字段名使用小写蛇形命名（`snake_case`），业务表统一使用复数形式，不加无意义前缀（主库本身为 `fndeck` 专用库）。
2. **主键策略**：主库内部主键统一使用 `BIGSERIAL` 自增 `id`；面向外部 URL、API 与跨节点协议暴露的标识使用唯一 `slug` 或短随机标识（如 `public_id` / `node_uid`），避免暴露自增规律。
3. **GoFrame 自动时间与软删除**：
   - 所有核心业务表统一包含 `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`、`updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`。
   - 支持逻辑删除的表包含 `deleted_at TIMESTAMPTZ NULL`，由 GoFrame ORM 自动维护时间与软删除过滤；**禁止在业务代码手工写入时间字段或手写 `deleted_at IS NULL`**。
   - 软删除表的业务唯一索引统一采用 PostgreSQL 部分唯一索引：`WHERE deleted_at IS NULL`，确保删除后同名资源可重新创建。
4. **中文注释强制要求**：在迁移 SQL 中必须为每张表和每个核心字段编写 `COMMENT ON TABLE / COLUMN`，确保 `gf gen dao` 自动同步生成清晰字段注释。
5. **敏感字段加密**：用户密码使用 `bcrypt` / `argon2id` 单向哈希；PAT 令牌仅存 `SHA-256` 哈希（明文仅创建时返回一次）；应用环境变量值使用 `AES-256-GCM` 密文落盘。

---

## 2. 首版核心表清单（共 11 张）

### 一、用户与 RBAC 权限域（4 张）

#### 1. `users`（平台用户表）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 用户主键 ID |
| `username` | `VARCHAR(64)` | NOT NULL | 登录用户名（未删除唯一） |
| `email` | `VARCHAR(128)` | NOT NULL | 邮箱地址（未删除唯一） |
| `password_hash` | `VARCHAR(255)` | NOT NULL | 密码单向哈希值 |
| `display_name` | `VARCHAR(64)` | NOT NULL DEFAULT '' | 显示昵称 |
| `avatar_url` | `VARCHAR(512)` | NOT NULL DEFAULT '' | 用户头像地址（支持由 Casdoor 等外部单点登录自动同步） |
| `system_role` | `VARCHAR(32)` | NOT NULL DEFAULT 'user' | 系统级角色：`super_admin` / `user` |
| `status` | `SMALLINT` | NOT NULL DEFAULT 1 | 账号状态：`1` 正常、`0` 禁用 |
| `last_login_at` | `TIMESTAMPTZ` | NULL | 最近登录时间 |
| `created_at` / `updated_at` / `deleted_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新/软删除时间 |

- **索引**：`UNIQUE(username) WHERE deleted_at IS NULL`、`UNIQUE(email) WHERE deleted_at IS NULL`。

#### 2. `workspaces`（工作空间表）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 工作空间主键 ID |
| `slug` | `VARCHAR(64)` | NOT NULL | 空间唯一标识（用于泛域名第二段，小写字母/数字/连字符） |
| `name` | `VARCHAR(64)` | NOT NULL | 空间显示名称 |
| `owner_user_id` | `BIGINT` | NOT NULL, FK -> `users.id` | 空间创建者/所有者用户 ID |
| `quota_json` | `JSONB` | NOT NULL DEFAULT '{}' | 空间配额（最大应用数、总 CPU/内存、最大 PG Schema 数、是否允许自定义镜像） |
| `created_at` / `updated_at` / `deleted_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新/软删除时间 |

- **索引**：`UNIQUE(slug) WHERE deleted_at IS NULL`、`INDEX(owner_user_id)`。

#### 3. `workspace_members`（工作空间成员与角色表）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 成员关系主键 ID |
| `workspace_id` | `BIGINT` | NOT NULL, FK -> `workspaces.id` | 所属工作空间 ID |
| `user_id` | `BIGINT` | NOT NULL, FK -> `users.id` | 成员用户 ID |
| `role` | `VARCHAR(32)` | NOT NULL | 空间角色：`workspace_owner` / `developer` / `viewer` |
| `created_at` / `updated_at` / `deleted_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新/软删除时间 |

- **索引**：`UNIQUE(workspace_id, user_id) WHERE deleted_at IS NULL`、`INDEX(user_id)`。

#### 3.5 `app_members`（应用级协作者表，迁移 `000019`）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 主键 ID |
| `app_id` | `BIGINT` | NOT NULL, FK -> `apps.id` | 关联应用 ID |
| `user_id` | `BIGINT` | NOT NULL, FK -> `users.id` | 协作者用户 ID |
| `role` | `VARCHAR(32)` | NOT NULL DEFAULT 'developer' | 应用协作角色：`developer`（开发与发版）/ `viewer`（只读查看） |
| `created_by` | `BIGINT` | NOT NULL DEFAULT 0 | 添加该协作者的操作人用户 ID |
| `created_at` / `updated_at` / `deleted_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新/软删除时间 |

- **索引**：`UNIQUE(app_id, user_id) WHERE deleted_at IS NULL`、`INDEX(user_id) WHERE deleted_at IS NULL`。

#### 4. `api_tokens`（个人访问令牌 PAT 表）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 令牌主键 ID |
| `user_id` | `BIGINT` | NOT NULL, FK -> `users.id` | 令牌所属用户 ID |
| `workspace_id` | `BIGINT` | NULL, FK -> `workspaces.id` | 限定作用的工作空间 ID（NULL 表示按用户权限跨空间） |
| `name` | `VARCHAR(64)` | NOT NULL | 令牌备注名称（如 `cursor-mcp`、`ci-cli`） |
| `token_prefix` | `VARCHAR(16)` | NOT NULL | 令牌明文前 8 位（用于列表识别，不含完整密文） |
| `token_hash` | `CHAR(64)` | NOT NULL UNIQUE | 完整令牌 SHA-256 哈希 |
| `scopes` | `JSONB` | NOT NULL DEFAULT '[]' | 授权范围数组（如 `["apps:read","apps:write","logs:read"]`） |
| `last_used_at` | `TIMESTAMPTZ` | NULL | 最近使用时间 |
| `expires_at` | `TIMESTAMPTZ` | NULL | 过期时间（NULL 表示不过期） |
| `revoked_at` | `TIMESTAMPTZ` | NULL | 吊销时间 |
| `created_at` / `updated_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新时间 |

- **索引**：`UNIQUE(token_hash)`、`INDEX(user_id)`、`INDEX(workspace_id)`。

---

### 二、异构节点与调度池域（2 张）

#### 5. `node_pools`（节点池表）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 节点池主键 ID |
| `slug` | `VARCHAR(64)` | NOT NULL | 节点池唯一标识（如 `public-k3s`、`private-docker`） |
| `name` | `VARCHAR(64)` | NOT NULL | 节点池显示名称 |
| `driver_type` | `VARCHAR(32)` | NOT NULL | 底层驱动类型：`k3s-knative` / `docker` |
| `visibility` | `VARCHAR(32)` | NOT NULL DEFAULT 'private' | 可见策略：`public`（全部空间可用）/ `whitelist`（指定空间）/ `admin_only`（仅超管） |
| `allowed_workspaces` | `JSONB` | NOT NULL DEFAULT '[]' | 白名单空间 ID 数组（`visibility=whitelist` 时生效） |
| `default_limits_json` | `JSONB` | NOT NULL DEFAULT '{}' | 该节点池默认单应用资源上限（CPU、内存、最大副本、超时） |
| `created_at` / `updated_at` / `deleted_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新/软删除时间 |

- **索引**：`UNIQUE(slug) WHERE deleted_at IS NULL`。

#### 6. `nodes`（接入节点表）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 节点主键 ID |
| `node_uid` | `VARCHAR(64)` | NOT NULL UNIQUE | 节点全局唯一标识（Agent 握手 `X-Agent-ID`） |
| `pool_id` | `BIGINT` | NOT NULL, FK -> `node_pools.id` | 归属节点池 ID |
| `name` | `VARCHAR(64)` | NOT NULL | 节点备注名 |
| `region` | `VARCHAR(64)` | NOT NULL DEFAULT '' | 所属地域/机房分组标识（迁移 `000017`，如 `cn-east` / `hk`，用于边缘网关与算力节点同区亲和调度） |
| `driver_type` | `VARCHAR(32)` | NOT NULL | 驱动类型：`k3s-knative` / `docker`（与所属池一致） |
| `agent_token_hash` | `CHAR(64)` | NOT NULL | Agent 持久认证令牌 SHA-256 哈希 |
| `direct_ingress_url` | `VARCHAR(255)` | NOT NULL DEFAULT '' | 可选直连入口地址（K3s 有同网段/公网 Ingress 时使用，空则走隧道） |
| `status` | `VARCHAR(32)` | NOT NULL DEFAULT 'offline' | 节点状态：`online` / `offline` / `draining` |
| `arch` | `VARCHAR(32)` | NOT NULL DEFAULT '' | CPU 架构（`amd64` / `arm64`） |
| `metrics_json` | `JSONB` | NOT NULL DEFAULT '{}' | 最近心跳上报的资源概览（CPU/内存/活跃实例数） |
| `last_heartbeat_at` | `TIMESTAMPTZ` | NULL | 最近心跳时间 |
| `created_at` / `updated_at` / `deleted_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新/软删除时间 |

- **索引**：`UNIQUE(node_uid)`、`INDEX(pool_id, status)`、`INDEX(region) WHERE deleted_at IS NULL`。

#### 6.5 `edge_gateways`（独立边缘入口网关表，迁移 `000015`）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 边缘网关主键 ID |
| `gateway_uid` | `VARCHAR(64)` | NOT NULL | 网关全局唯一标识（握手 `X-Gateway-ID`，未删除唯一） |
| `name` | `VARCHAR(64)` | NOT NULL | 网关备注名称 |
| `region` | `VARCHAR(64)` | NOT NULL DEFAULT '' | 区域或分组标签（留空表示全局通用） |
| `public_url` | `VARCHAR(255)` | NOT NULL DEFAULT '' | 可选：控制台公网入口展示地址（留空时自动展示网关上报的 `FNDECK_PUBLIC_URL`） |
| `agent_ws_url` | `VARCHAR(255)` | NOT NULL DEFAULT '' | 可选：控制台手动覆盖的 Agent 数据隧道地址（留空时自动采用网关编排上报或自动发现地址） |
| `peer_url` | `VARCHAR(255)` | NOT NULL DEFAULT '' | 可选：控制台手动覆盖的跨网关兜底转发地址（留空时自动推导） |
| `token_hash` | `CHAR(64)` | NOT NULL | 网关持久认证令牌 SHA-256 哈希 |
| `weight` | `INT` | NOT NULL DEFAULT 100 | 调度权重（1~1000） |
| `max_agents` | `INT` | NOT NULL DEFAULT 0 | 最大可接入 Agent 隧道数（0 表示不限） |
| `status` | `VARCHAR(32)` | NOT NULL DEFAULT 'offline' | 运行状态：`online` / `offline` / `draining` / `disabled` |
| `draining` | `BOOLEAN` | NOT NULL DEFAULT FALSE | 是否处于排空维护模式 |
| `connected_agents` / `active_conns` / `blocked_ips_count` | `INT` | NOT NULL DEFAULT 0 | 实时已连 Agent 数、活跃连接数与联防封禁 IP 数 |
| `version` / `arch` / `metrics_json` | `VARCHAR / JSONB` | DEFAULT | 版本、架构及最近心跳指标（含日志队列水位） |
| `last_heartbeat_at` / `created_at` / `updated_at` / `deleted_at` | `TIMESTAMPTZ` | 标准字段 | 心跳与 GoFrame 自动维护时间字段 |

- **索引**：`UNIQUE(gateway_uid) WHERE deleted_at IS NULL`、`INDEX(status, region)`。

#### 6.6 `app_deployments`（应用跨节点多实例部署表，迁移 `000016`）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 部署记录主键 ID |
| `app_id` | `BIGINT` | NOT NULL | 所属应用 ID |
| `node_id` | `BIGINT` | NOT NULL | 承接该应用副本的算力节点 ID |
| `desired_replicas` | `INT` | NOT NULL DEFAULT 1 | 本节点期望最低副本数 |
| `max_replicas` | `INT` | NOT NULL DEFAULT 1 | 本节点允许自动扩容的最大副本数 |
| `ready_replicas` | `INT` | NOT NULL DEFAULT 0 | 本节点当前运行就绪副本数（由心跳回写） |
| `active_conns` | `INT` | NOT NULL DEFAULT 0 | 本节点该应用当前在途活跃连接数（由心跳回写） |
| `weight` | `INT` | NOT NULL DEFAULT 100 | 该节点后端路由权重（1~1000） |
| `status` | `VARCHAR(32)` | NOT NULL DEFAULT 'pending' | 节点部署状态：`pending` / `running` / `sleeping` / `draining` / `error` |
| `draining` | `BOOLEAN` | NOT NULL DEFAULT FALSE | 是否处于排空下线中（`true` 时不再分配新请求与新长连接） |
| `endpoints_json` | `JSONB` | NOT NULL DEFAULT '[]' | 本节点各容器副本实时状态与本地端口映射清单（JSONB） |
| `last_sync_at` | `TIMESTAMPTZ` | NULL | 最近一次下发或心跳同步时间 |
| `created_at` / `updated_at` / `deleted_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新/软删除时间 |

- **索引**：`UNIQUE(app_id, node_id) WHERE deleted_at IS NULL`、`INDEX(node_id, status) WHERE deleted_at IS NULL`。
- **兼容迁移**：`000016` 自动将存量应用的 `assigned_node_id` 平滑回填为初始 `app_deployments` 记录，保持向后兼容。

#### 6.7 `app_ports`（应用四层裸 TCP / UDP(KCP) 公网端口暴露映射表，迁移 `000016`）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 端口映射主键 ID |
| `app_id` | `BIGINT` | NOT NULL | 所属应用 ID |
| `protocol` | `VARCHAR(16)` | NOT NULL | 传输层协议：`tcp` 或 `udp`（KCP/游戏服选 `udp`） |
| `container_port` | `INT` | NOT NULL | 容器内部业务监听端口（1~65535） |
| `public_port` | `INT` | NOT NULL | 边缘网关公网端口池自动分配或指定的对外端口（默认从 `30000-39999` 分配） |
| `enabled` | `BOOLEAN` | NOT NULL DEFAULT TRUE | 是否启用对外转发 |
| `note` | `VARCHAR(128)` | NOT NULL DEFAULT '' | 端口用途备注（如 KCP 战斗服、TCP 游戏网关） |
| `created_at` / `updated_at` / `deleted_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新/软删除时间 |

- **索引**：`UNIQUE(protocol, public_port) WHERE deleted_at IS NULL`、`UNIQUE(app_id, protocol, container_port) WHERE deleted_at IS NULL`、`INDEX(app_id, enabled) WHERE deleted_at IS NULL`。

---

### 三、应用与发版配置域（3 张）

#### 7. `apps`（迷你应用主表）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 应用主键 ID |
| `workspace_id` | `BIGINT` | NOT NULL, FK -> `workspaces.id` | 所属工作空间 ID |
| `pool_id` | `BIGINT` | NOT NULL, FK -> `node_pools.id` | 目标调度节点池 ID（支持修改实现一键迁移） |
| `assigned_node_id` | `BIGINT` | NULL, FK -> `nodes.id` | 兼容保留的主执行节点 ID（完整跨节点多实例分布记录在 `app_deployments`） |
| `slug` | `VARCHAR(64)` | NOT NULL | 应用短名（空间内唯一，构成 `<app>.<ws>.fn.<domain>`） |
| `mode` | `VARCHAR(16)` | NOT NULL | 运行轨道：`code`（热加载）/ `image`（自定义镜像） |
| `runtime` | `VARCHAR(32)` | NOT NULL DEFAULT '' | 代码运行时：`node` / `bun` / `python`（`mode=code` 时必填） |
| `active_release_id` | `BIGINT` | NULL | 当前生效发布版本 ID |
| `auth_mode` | `VARCHAR(16)` | NOT NULL DEFAULT 'public' | 访问控制：`public`（公开）/ `token`（需携带访问令牌） |
| `access_token_hash` | `CHAR(64)` | NOT NULL DEFAULT '' | 应用访问令牌哈希（`auth_mode=token` 时生效） |
| `data_token_hash` | `CHAR(64)` | NOT NULL | 应用内置数据 API 专属令牌哈希 |
| `enable_postgres` | `BOOLEAN` | NOT NULL DEFAULT FALSE | 是否开启进阶独立 PostgreSQL Schema |
| `pg_schema_name` | `VARCHAR(64)` | NOT NULL DEFAULT '' | 分配的独立 PG Schema 名称 |
| `pg_dsn_cipher` | `TEXT` | NOT NULL DEFAULT '' | 加密存储的独立 PG 连接串（AES-256-GCM） |
| `scale_config_json` | `JSONB` | NOT NULL DEFAULT '{}' | 扩缩容与资源上限（`min_scale`/`max_scale`/`concurrency`/`idle_timeout`/`cpu`/`memory`/`timeout`） |
| `rate_limit_qps` | `INTEGER` | NOT NULL DEFAULT 20 | 网关入口默认 QPS 限流阈值 |
| `routing_strategy` | `VARCHAR(32)` | NOT NULL DEFAULT 'least_conn' | 多实例路由策略：`least_conn` / `round_robin` / `consistent_hash`（迁移 `000016`） |
| `sticky_key` | `VARCHAR(128)` | NOT NULL DEFAULT '' | 粘性路由键提取规则（如 `query:room_id`、`header:X-Room-ID`、`cookie:sid`、`client_ip`，迁移 `000016`） |
| `status` | `VARCHAR(32)` | NOT NULL DEFAULT 'created' | 应用状态：`created` / `deploying` / `sleeping` / `running` / `error` |
| `created_at` / `updated_at` / `deleted_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新/软删除时间 |

- **索引**：`UNIQUE(workspace_id, slug) WHERE deleted_at IS NULL`、`INDEX(pool_id)`、`INDEX(assigned_node_id)`。

#### 8. `app_releases`（应用发布版本表）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 发布版本主键 ID |
| `app_id` | `BIGINT` | NOT NULL, FK -> `apps.id` | 所属应用 ID |
| `version_no` | `INTEGER` | NOT NULL | 应用内递增版本号（1, 2, 3...） |
| `mode` | `VARCHAR(16)` | NOT NULL | 本次发布轨道：`code` / `image` |
| `artifact_path` | `VARCHAR(255)` | NOT NULL DEFAULT '' | 代码包相对存储路径（位于 Hub 持久化卷） |
| `artifact_sha256` | `CHAR(64)` | NOT NULL DEFAULT '' | 代码包内容 SHA-256 校验值 |
| `deps_hash` | `CHAR(64)` | NOT NULL DEFAULT '' | 依赖清单规范化哈希（用于命中节点缓存） |
| `entry_point` | `VARCHAR(128)` | NOT NULL DEFAULT '' | 代码入口文件（如 `index.js` / `main.py`） |
| `image_ref` | `VARCHAR(255)` | NOT NULL DEFAULT '' | 自定义容器镜像地址（`mode=image` 时使用） |
| `container_port` | `INTEGER` | NOT NULL DEFAULT 8080 | 容器监听端口 |
| `command_json` | `TEXT` | NOT NULL DEFAULT '' | 自定义容器镜像覆盖启动命令 JSON 数组（迁移 `000018`，重启/回滚/迁移时自动恢复） |
| `status` | `VARCHAR(32)` | NOT NULL DEFAULT 'pending' | 发布状态：`pending` / `building_deps` / `active` / `superseded` / `failed` |
| `build_logs` | `TEXT` | NOT NULL DEFAULT '' | 依赖装包或发布阶段摘要日志 |
| `note` | `VARCHAR(255)` | NOT NULL DEFAULT '' | 发布说明 |
| `created_by` | `BIGINT` | NOT NULL, FK -> `users.id` | 发布操作人用户 ID |
| `created_at` / `updated_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新时间 |

- **索引**：`UNIQUE(app_id, version_no)`、`INDEX(app_id, created_at DESC)`。

#### 9. `app_envs`（应用加密环境变量表）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 环境变量主键 ID |
| `app_id` | `BIGINT` | NOT NULL, FK -> `apps.id` | 所属应用 ID |
| `env_key` | `VARCHAR(128)` | NOT NULL | 环境变量键名（如 `OPENAI_API_KEY`） |
| `env_value_cipher` | `TEXT` | NOT NULL | 环境变量值密文（AES-256-GCM 编码） |
| `is_secret` | `BOOLEAN` | NOT NULL DEFAULT TRUE | 是否敏感字段（为真时接口与日志永不回显明文） |
| `created_at` / `updated_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新时间 |

- **索引**：`UNIQUE(app_id, env_key)`。

---

### 四、内置轻量数据层域（2 张）

#### 10. `app_kv`（应用内置 KV 存储表 — 无 Redis 时的降级后端，迁移 `000020` 扩展 `version`）
> **运行时存储路由说明**：当 Hub 配置了 `FNDECK_REDIS_URL`（支持单机 / 哨兵 / Redis Cluster）时，`/data/v1/kv` 读写直接路由至 Redis（数据键 `fnd:kv:{app:<app_id>}:<key>`、同槽位容量元键 `fnd:kvmeta:{app:<app_id>}:bytes`，均带 Hash Tag 兼容 Cluster 分片，写入/局部合并/原子增减/安全删除均走极短 O(1) Lua `EVALSHA` 1 次 RTT 完成并按字节容量限额，彻底消除新建键 `SCAN` 与键数硬封顶）；未配置 Redis 时自动透明降级读写 `app_kv`，提供一致的 `version` 乐观锁与原子并发语义。

| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `app_id` | `BIGINT` | PK(复合), FK -> `apps.id` | 所属应用 ID（强隔离命名空间） |
| `kv_key` | `VARCHAR(255)` | PK(复合) | 键名（支持按前缀查询） |
| `kv_value` | `JSONB` | NOT NULL | JSON 格式键值内容 |
| `version` | `BIGINT` | NOT NULL DEFAULT 1 | 记录单调递增版本号（迁移 `000020`，用于乐观锁 CAS 与安全解锁） |
| `expires_at` | `TIMESTAMPTZ` | NULL | 过期时间（NULL 表示永不过期） |
| `created_at` / `updated_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新时间 |

- **索引**：主键 `(app_id, kv_key)`（同时支撑 `kv_key LIKE 'prefix%'` 前缀扫描，搭配 `varchar_pattern_ops`）、`INDEX(expires_at) WHERE expires_at IS NOT NULL`（供后台定时清理过期键）。

#### 11. `app_collection_items`（应用内置轻量文档/集合表）
| 字段 | 类型 | 约束 | 中文注释 |
| :--- | :--- | :--- | :--- |
| `id` | `BIGSERIAL` | PK | 文档主键 ID |
| `app_id` | `BIGINT` | NOT NULL, FK -> `apps.id` | 所属应用 ID（强隔离命名空间） |
| `collection_name` | `VARCHAR(64)` | NOT NULL | 集合/表名称（如 `scores`、`messages`） |
| `doc` | `JSONB` | NOT NULL | 文档 JSON 数据 |
| `created_at` / `updated_at` | `TIMESTAMPTZ` | 标准字段 | 创建/更新时间 |

- **索引**：`INDEX(app_id, collection_name, id DESC)`、`GIN(doc jsonb_path_ops)`（支撑轻量字段等值筛选）。

---

### 五、平台治理、自定义域名、定时任务与审计域（`000002` + `000003`，共 6 张）

#### 12. `system_settings`（系统动态配置表）
- 承载 OTLP 日志/指标、S3 对象存储与平台基础策略（注册开关、站点名称、默认泛域名），`value_cipher` 全量采用 AES-256-GCM 加密存库并支持运行期热生效。

#### 13. `user_groups` & 14. `user_group_members`（用户组与成员关联表）
- 定义组级配额模板 `quota_json`（`max_apps`、`max_replicas`、`max_cpu_cores`、`max_memory_mb`、`allow_custom_image`、`allow_postgres`）与显式授权节点池数组 `allowed_pool_ids`；非超管用户创建/更新应用或查看节点池时由 `policy.ResolveUserPolicy` 强制聚合生效。

#### 15. `app_domains`（应用自定义独立域名表）
- 记录应用绑定的独立域名（规范化小写全局唯一 `WHERE deleted_at IS NULL`）、启用开关 `enabled` 与 DNS 校验令牌 `verify_token`；网关 `HookBeforeServe` 命中后走与泛域名一致的限流、鉴权、遥测与隧道转发链路。

#### 16. `app_crons`（应用定时任务触发器表）
- 记录标准 5 段 Cron 表达式、时区、触发 HTTP 方法/路径、可选 JSON 请求体、启停状态及最近执行时间/状态码/耗时/错误信息；Hub 后台调度器在集群模式下通过 Redis `SET NX` 按分钟槽位分布式防重触发。

#### 17. `audit_logs`（平台操作审计日志表）
- 只追加记录关键控制面操作（应用创建/改配/删除/环境变量变更、域名绑定、Cron 变更与手动触发、节点池与节点管理、用户/用户组及系统配置变更），所有含 `password`/`secret`/`token`/`dsn` 字段强制脱敏。

---

### 六、计费与账务域（`000004` 已迁移落地，详见 [BILLING.md](BILLING.md)）

一期按量计费（个人账号结算，暂不含充值）规划新增 4 张核心表：
- `user_billing_accounts`（用户个人计费账户表：微元余额、体验金、信用额度、欠费状态）
- `billing_daily_limits`（按量计费防刷资源上限表：支持个人全局与单应用级防刷阈值；迁移 `000010` / `000013` 扩展至四大类十五项细粒度限额：云函数月度 vCPUs/GBs/调用次数/出网流量、云数据库容量/每日 RU·WU/集合数/索引数、云存储容量/月度上传与下载次数/出网流量、前端网页托管容量/月度出网流量，并兼容旧版混合日限字段）
- `billing_usage_hourly`（小时级用量与账单明细表：记录云函数双维度算力 `fn_vcpu_sec / fn_idle_vcpu_sec / fn_gbs / fn_idle_gbs` 与调用/出网共 6 项、数据层 3 项，以及迁移 `000008` 拆分的云存储 4 项 `storage_bytes / storage_upload_ops / storage_download_ops / storage_egress_bytes` 与前端静态托管 3 项 `static_bytes / static_requests / static_egress_bytes`、节点池倍率及单价快照）
- `billing_ledger`（不可变资金与调账流水表：记录按量扣费、体验金发放、人工调账及未来充值/套餐交易）

二期应用级包月套餐（迁移 `000011` / `000012` / `000013` / `000014` 已落地）：
- `billing_plans`（包月套餐模板表：预置免费版/基础版/标准版/专业版/企业版/旗舰版/企业增强版/团队进阶版/团队旗舰版/企业至尊版 10 档，覆盖 0~29999 元/月，支持超管后台热改售价与四大类十五项配额，含云函数月度 `quota_monthly_vcpu_sec` 与 `quota_monthly_gbs` 双维度配额）
- `app_subscriptions`（应用级包月套餐订阅表：通过部分唯一索引 `uk_app_subscriptions_active` 保证每个应用同时有且仅有 1 个生效套餐，存量未选应用默认归属「免费版」；记录周期、配额快照、`overage_payg` 超额转按量开关与自动续费标记；原 `user_subscriptions` 已在 `000012` 移除）
- 远期在线支付预留表 `billing_orders`，详见 [计费与商业化设计](BILLING.md)。

---

### 七、云开发扩展域（`000005`，详见 [CLOUD-DEV.md](CLOUD-DEV.md)）

补齐应用级云存储、前端静态网页托管与主动告警通知，规划新增 4 张核心表：
- `app_files`（应用云存储文件元数据表：按应用隔离对象键、公开/私有标志、体积与哈希）
- `app_static_sites`（前端静态网页托管版本表：记录版本清单、文件数、总字节数、SPA 路由回退开关与生效状态）
- `alert_channels`（监控与计费告警渠道表：Webhook 地址、加密请求头、订阅事件集合、低余额阈值与冷却时间）
- `alert_events`（告警触发与投递审计历史表：记录级别、事件内容、投递状态与失败原因）

---

### 八、用户数据资源池域（`000006` 已迁移落地）

将用户业务 PostgreSQL Schema 与用户 KV Redis 从 Hub 控制面主库彻底物理隔离，新增 2 张核心表并扩展关联字段：
- `data_pools`（PG / Redis 数据资源池表：记录引擎类型 `pg/redis`、可见策略 `public/whitelist/admin_only`、默认池标记与备注）
- `data_nodes`（数据节点实例表：归属指定数据池，支持 `standalone / primary_replica / sentinel / cluster` 形态，主连接串与可选只读从库连接串全部 AES-256-GCM 加密落库，界面仅展示脱敏 `endpoint_preview`）
- `node_pools` 扩展 `default_pg_pool_id` 与 `default_redis_pool_id`，实现算力池与数据池的就近亲和默认关联
- `apps` 扩展 `pg_node_id` 与 `redis_node_id`，实现跨应用水平分库、独立 KV Redis 物理隔离及精准容量计费采样

---

### 九、跨节点池迁移任务域（`000009` 已迁移落地）

为支撑应用跨算力节点池的安全全量数据迁移、自动重试、失败自动回退与 Hub 重启自愈，新增 1 张核心任务表：
- `app_migrations`（应用跨节点池迁移任务与进度审计表）：
  - 记录源/目标算力池与节点（`source_pool_id`/`target_pool_id`/`source_node_id`/`target_node_id`）、自动解析的源/目标 PG 与 Redis 数据节点（`source_pg_node_id`/`target_pg_node_id`/`source_redis_node_id`/`target_redis_node_id`）、迁移前状态与扩缩容配置快照（`source_status`/`source_scale_config_json`）。
  - 记录数据搬迁标志（`migrate_pg`/`migrate_redis`）、短暂维护冻结标志（`data_frozen`，纯算力迁移为 `false` 保持零停机）、执行状态机（`status`：`running`/`succeeded`/`rolled_back`/`failed`；`stage`：`preflight`/`migrate_pg`/`migrate_redis`/`deploy_target`/`cutover`/`cleanup`/`rolling_back`/`done`）、进度百分比（`progress`）、自动重试计数（`retry_count`/`max_retries`）与完整时间线日志（`logs_text`）。
  - 通过部分唯一索引 `uk_app_migrations_running ON app_migrations (app_id) WHERE status = 'running'` 在数据库层杜绝同一应用并发发起多次迁移。

---

## 3. 迁移升级与代码生成工作流

每次修改主数据库结构时，严格执行以下固定步骤：
1. 在 `server/manifest/migrations/` 新增成对 SQL 脚本（如 `000002_add_xxx.up.sql` 与 `000002_add_xxx.down.sql`），补齐 `COMMENT ON TABLE / COLUMN`。
2. 对目标 PostgreSQL 执行迁移验证升级与回滚：
   - 升级：`go run ./cmd/migrate -action up`
   - 核验版本：`go run ./cmd/migrate -action version`
   - 必要时测试回滚：`go run ./cmd/migrate -action down -steps 1`
3. 迁移成功后，在 `server/` 目录执行 `gf gen dao`，同步更新 `internal/dao`、`internal/model/do`、`internal/model/entity`。
4. 严禁手工修改 `dao` / `do` / `entity` 生成文件来绕过迁移脚本。

---

## 4. 云关系数据库（独立 PG Schema + HTTP SQL 代理）执行规范

开启 `enable_postgres = true` 的应用（支持创建时开启，也支持通过 `PATCH /apps/{app}` 对已有应用补开）拥有独立隔离 Schema（`app_<workspace_id>_<app_id>`）与低权限专属角色（`fnd_app_<workspace_id>_<app_id>`，撤销 `public` 权限）。

### 4.1 共享连接池 + 事务级角色强隔离
为避免 K3s 函数 0→N 扩容时打爆 PostgreSQL 连接数，`/data/v1/sql` 与 `/data/v1/sql/batch` **不为每个应用单独创建连接池**，而是在 Hub 共享连接池上按以下固定事务步骤执行：
1. 开启数据库事务（`BEGIN`）。
2. 执行 `SET LOCAL ROLE fnd_app_<workspace_id>_<app_id>` 切换至该应用的低权限角色（事务结束自动复位，绝不污染连接池中后续其他租户的请求）。
3. 执行 `SET LOCAL search_path = app_<workspace_id>_<app_id>` 锁死默认命名空间。
4. 执行 `SET LOCAL statement_timeout = '5000ms'`（可按配置调整，默认 5 秒，上限 30 秒）防止慢查询拖死全局。
5. 使用标准参数化占位符（`$1, $2, ...`）执行目标 SQL，严格禁止字符串拼接参数。
6. 校验并截断单次返回行数（默认上限 `1000` 行，防大表 `SELECT *` 撑爆内存），最后提交事务。

### 4.2 安全护栏与多 PG 实例扩展预留
- **禁止跨租户与危险会话指令**：因已切换至无 `SUPERUSER / CREATEDB / CREATEROLE` 权限的专属角色且撤销 `public` 权限，应用即使手写 `SELECT * FROM users` 或跨 Schema 查询也会被 PostgreSQL 内核直接拒绝；同时入口层拒绝明显越权或重置角色的语句（如 `RESET ROLE` / `SET ROLE` / `COPY ... PROGRAM`）。
- **单应用并发配额**：按 `app_id` 限制同时在途的 SQL 请求并发数（默认 10），防止单一异常应用耗尽共享连接池。
- **多 PG 实例与数据池扩展**：`apps.pg_node_id` 与 `apps.pg_dsn_cipher` 已按应用粒度记录绑定的数据节点与加密连接串，接入多台 PG 实例、主从读写分离或外部高可用 PG 集群（如 CloudNativePG / Patroni）时，直接通过「PG 数据池」可视化纳管与均衡分配，无需改动函数业务代码。
