-- fndeck 主数据库初始化迁移脚本（PostgreSQL 16+）
-- 包含首版 11 张核心表：用户与 RBAC 权限域、异构节点域、应用与发版域、内置轻量数据域

-- ============================================================================
-- 一、用户与 RBAC 权限域
-- ============================================================================

CREATE TABLE users (
    id            BIGSERIAL    PRIMARY KEY,
    username      VARCHAR(64)  NOT NULL,
    email         VARCHAR(128) NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    display_name  VARCHAR(64)  NOT NULL DEFAULT '',
    system_role   VARCHAR(32)  NOT NULL DEFAULT 'user',
    status        SMALLINT     NOT NULL DEFAULT 1,
    last_login_at TIMESTAMPTZ  NULL,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at    TIMESTAMPTZ  NULL
);

COMMENT ON TABLE  users               IS '平台用户表';
COMMENT ON COLUMN users.id            IS '用户主键 ID';
COMMENT ON COLUMN users.username      IS '登录用户名（未删除唯一）';
COMMENT ON COLUMN users.email         IS '邮箱地址（未删除唯一）';
COMMENT ON COLUMN users.password_hash IS '密码单向哈希值';
COMMENT ON COLUMN users.display_name  IS '用户显示昵称';
COMMENT ON COLUMN users.system_role   IS '系统级角色：super_admin / user';
COMMENT ON COLUMN users.status        IS '账号状态：1 正常、0 禁用';
COMMENT ON COLUMN users.last_login_at IS '最近登录时间';
COMMENT ON COLUMN users.created_at    IS '创建时间';
COMMENT ON COLUMN users.updated_at    IS '更新时间';
COMMENT ON COLUMN users.deleted_at    IS '软删除时间';

CREATE UNIQUE INDEX uk_users_username_active ON users (username) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX uk_users_email_active    ON users (email)    WHERE deleted_at IS NULL;

CREATE TABLE workspaces (
    id            BIGSERIAL   PRIMARY KEY,
    slug          VARCHAR(64) NOT NULL,
    name          VARCHAR(64) NOT NULL,
    owner_user_id BIGINT      NOT NULL REFERENCES users(id),
    quota_json    JSONB       NOT NULL DEFAULT '{}'::jsonb,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at    TIMESTAMPTZ NULL
);

COMMENT ON TABLE  workspaces               IS '工作空间表（多租户与配额隔离边界）';
COMMENT ON COLUMN workspaces.id            IS '工作空间主键 ID';
COMMENT ON COLUMN workspaces.slug          IS '空间唯一标识（用于泛域名第二段，小写字母/数字/连字符）';
COMMENT ON COLUMN workspaces.name          IS '空间显示名称';
COMMENT ON COLUMN workspaces.owner_user_id IS '空间所有者用户 ID';
COMMENT ON COLUMN workspaces.quota_json    IS '空间资源配额配置（JSONB）';
COMMENT ON COLUMN workspaces.created_at    IS '创建时间';
COMMENT ON COLUMN workspaces.updated_at    IS '更新时间';
COMMENT ON COLUMN workspaces.deleted_at    IS '软删除时间';

CREATE UNIQUE INDEX uk_workspaces_slug_active ON workspaces (slug) WHERE deleted_at IS NULL;
CREATE INDEX        idx_workspaces_owner      ON workspaces (owner_user_id);

CREATE TABLE workspace_members (
    id           BIGSERIAL   PRIMARY KEY,
    workspace_id BIGINT      NOT NULL REFERENCES workspaces(id),
    user_id      BIGINT      NOT NULL REFERENCES users(id),
    role         VARCHAR(32) NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at   TIMESTAMPTZ NULL
);

COMMENT ON TABLE  workspace_members              IS '工作空间成员与角色关联表';
COMMENT ON COLUMN workspace_members.id           IS '成员关系主键 ID';
COMMENT ON COLUMN workspace_members.workspace_id IS '所属工作空间 ID';
COMMENT ON COLUMN workspace_members.user_id      IS '成员用户 ID';
COMMENT ON COLUMN workspace_members.role         IS '空间角色：workspace_owner / developer / viewer';
COMMENT ON COLUMN workspace_members.created_at   IS '创建时间';
COMMENT ON COLUMN workspace_members.updated_at   IS '更新时间';
COMMENT ON COLUMN workspace_members.deleted_at   IS '软删除时间';

CREATE UNIQUE INDEX uk_workspace_members_active ON workspace_members (workspace_id, user_id) WHERE deleted_at IS NULL;
CREATE INDEX        idx_workspace_members_user  ON workspace_members (user_id);

CREATE TABLE api_tokens (
    id           BIGSERIAL   PRIMARY KEY,
    user_id      BIGINT      NOT NULL REFERENCES users(id),
    workspace_id BIGINT      NULL     REFERENCES workspaces(id),
    name         VARCHAR(64) NOT NULL,
    token_prefix VARCHAR(16) NOT NULL,
    token_hash   CHAR(64)    NOT NULL,
    scopes       JSONB       NOT NULL DEFAULT '[]'::jsonb,
    last_used_at TIMESTAMPTZ NULL,
    expires_at   TIMESTAMPTZ NULL,
    revoked_at   TIMESTAMPTZ NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE  api_tokens              IS '个人访问令牌（PAT）表，供 AI MCP 与 CLI 鉴权';
COMMENT ON COLUMN api_tokens.id           IS '令牌主键 ID';
COMMENT ON COLUMN api_tokens.user_id      IS '令牌所属用户 ID';
COMMENT ON COLUMN api_tokens.workspace_id IS '限定作用的工作空间 ID（NULL 表示按用户权限跨空间）';
COMMENT ON COLUMN api_tokens.name         IS '令牌备注名称';
COMMENT ON COLUMN api_tokens.token_prefix IS '令牌明文前缀（用于界面展示识别）';
COMMENT ON COLUMN api_tokens.token_hash   IS '完整令牌 SHA-256 哈希值';
COMMENT ON COLUMN api_tokens.scopes       IS '授权范围列表（JSONB 数组）';
COMMENT ON COLUMN api_tokens.last_used_at IS '最近使用时间';
COMMENT ON COLUMN api_tokens.expires_at   IS '过期时间（NULL 表示永不过期）';
COMMENT ON COLUMN api_tokens.revoked_at   IS '吊销时间';
COMMENT ON COLUMN api_tokens.created_at   IS '创建时间';
COMMENT ON COLUMN api_tokens.updated_at   IS '更新时间';

CREATE UNIQUE INDEX uk_api_tokens_hash      ON api_tokens (token_hash);
CREATE INDEX        idx_api_tokens_user     ON api_tokens (user_id);
CREATE INDEX        idx_api_tokens_ws       ON api_tokens (workspace_id);

-- ============================================================================
-- 二、异构节点与调度池域
-- ============================================================================

CREATE TABLE node_pools (
    id                  BIGSERIAL   PRIMARY KEY,
    slug                VARCHAR(64) NOT NULL,
    name                VARCHAR(64) NOT NULL,
    driver_type         VARCHAR(32) NOT NULL,
    visibility          VARCHAR(32) NOT NULL DEFAULT 'private',
    allowed_workspaces  JSONB       NOT NULL DEFAULT '[]'::jsonb,
    default_limits_json JSONB       NOT NULL DEFAULT '{}'::jsonb,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at          TIMESTAMPTZ NULL
);

COMMENT ON TABLE  node_pools                     IS '异构算力节点池表';
COMMENT ON COLUMN node_pools.id                  IS '节点池主键 ID';
COMMENT ON COLUMN node_pools.slug                IS '节点池唯一标识（如 public-k3s、private-docker）';
COMMENT ON COLUMN node_pools.name                IS '节点池显示名称';
COMMENT ON COLUMN node_pools.driver_type         IS '底层驱动类型：k3s-knative / docker';
COMMENT ON COLUMN node_pools.visibility          IS '可见策略：public / whitelist / admin_only';
COMMENT ON COLUMN node_pools.allowed_workspaces  IS '白名单空间 ID 数组（visibility=whitelist 时生效）';
COMMENT ON COLUMN node_pools.default_limits_json IS '默认单应用资源上限（CPU、内存、最大副本、超时）';
COMMENT ON COLUMN node_pools.created_at          IS '创建时间';
COMMENT ON COLUMN node_pools.updated_at          IS '更新时间';
COMMENT ON COLUMN node_pools.deleted_at          IS '软删除时间';

CREATE UNIQUE INDEX uk_node_pools_slug_active ON node_pools (slug) WHERE deleted_at IS NULL;

CREATE TABLE nodes (
    id                 BIGSERIAL    PRIMARY KEY,
    node_uid           VARCHAR(64)  NOT NULL,
    pool_id            BIGINT       NOT NULL REFERENCES node_pools(id),
    name               VARCHAR(64)  NOT NULL,
    driver_type        VARCHAR(32)  NOT NULL,
    agent_token_hash   CHAR(64)     NOT NULL,
    direct_ingress_url VARCHAR(255) NOT NULL DEFAULT '',
    status             VARCHAR(32)  NOT NULL DEFAULT 'offline',
    arch               VARCHAR(32)  NOT NULL DEFAULT '',
    metrics_json       JSONB        NOT NULL DEFAULT '{}'::jsonb,
    last_heartbeat_at  TIMESTAMPTZ  NULL,
    created_at         TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at         TIMESTAMPTZ  NULL
);

COMMENT ON TABLE  nodes                    IS '接入执行节点表（Agent 节点）';
COMMENT ON COLUMN nodes.id                 IS '节点主键 ID';
COMMENT ON COLUMN nodes.node_uid           IS '节点全局唯一标识（Agent 握手 X-Agent-ID）';
COMMENT ON COLUMN nodes.pool_id            IS '归属节点池 ID';
COMMENT ON COLUMN nodes.name               IS '节点备注名称';
COMMENT ON COLUMN nodes.driver_type        IS '节点驱动类型：k3s-knative / docker';
COMMENT ON COLUMN nodes.agent_token_hash   IS 'Agent 持久认证令牌 SHA-256 哈希';
COMMENT ON COLUMN nodes.direct_ingress_url IS '可选直连入口地址（空则走加密隧道转发）';
COMMENT ON COLUMN nodes.status             IS '节点在线状态：online / offline / draining';
COMMENT ON COLUMN nodes.arch               IS 'CPU 架构：amd64 / arm64';
COMMENT ON COLUMN nodes.metrics_json       IS '最近心跳上报的资源指标概览（JSONB）';
COMMENT ON COLUMN nodes.last_heartbeat_at  IS '最近心跳上报时间';
COMMENT ON COLUMN nodes.created_at         IS '创建时间';
COMMENT ON COLUMN nodes.updated_at         IS '更新时间';
COMMENT ON COLUMN nodes.deleted_at         IS '软删除时间';

CREATE UNIQUE INDEX uk_nodes_uid_active ON nodes (node_uid) WHERE deleted_at IS NULL;
CREATE INDEX        idx_nodes_pool_stat ON nodes (pool_id, status);

-- ============================================================================
-- 三、应用与发版配置域
-- ============================================================================

CREATE TABLE apps (
    id                BIGSERIAL   PRIMARY KEY,
    workspace_id      BIGINT      NOT NULL REFERENCES workspaces(id),
    pool_id           BIGINT      NOT NULL REFERENCES node_pools(id),
    assigned_node_id  BIGINT      NULL     REFERENCES nodes(id),
    slug              VARCHAR(64) NOT NULL,
    mode              VARCHAR(16) NOT NULL,
    runtime           VARCHAR(32) NOT NULL DEFAULT '',
    active_release_id BIGINT      NULL,
    auth_mode         VARCHAR(16) NOT NULL DEFAULT 'public',
    access_token_hash CHAR(64)    NOT NULL DEFAULT '',
    data_token_hash   CHAR(64)    NOT NULL,
    enable_postgres   BOOLEAN     NOT NULL DEFAULT FALSE,
    pg_schema_name    VARCHAR(64) NOT NULL DEFAULT '',
    pg_dsn_cipher     TEXT        NOT NULL DEFAULT '',
    scale_config_json JSONB       NOT NULL DEFAULT '{}'::jsonb,
    rate_limit_qps    INTEGER     NOT NULL DEFAULT 20,
    status            VARCHAR(32) NOT NULL DEFAULT 'created',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at        TIMESTAMPTZ NULL
);

COMMENT ON TABLE  apps                   IS '迷你应用主表';
COMMENT ON COLUMN apps.id                IS '应用主键 ID';
COMMENT ON COLUMN apps.workspace_id      IS '所属工作空间 ID';
COMMENT ON COLUMN apps.pool_id           IS '目标调度节点池 ID';
COMMENT ON COLUMN apps.assigned_node_id  IS '当前绑定执行节点 ID';
COMMENT ON COLUMN apps.slug              IS '应用短名（空间内唯一，构成泛域名第一段）';
COMMENT ON COLUMN apps.mode              IS '运行轨道：code（代码热加载）/ image（自定义镜像）';
COMMENT ON COLUMN apps.runtime           IS '代码运行时：node / python（mode=code 时有效）';
COMMENT ON COLUMN apps.active_release_id IS '当前生效的发布版本 ID';
COMMENT ON COLUMN apps.auth_mode         IS '公网访问控制：public / token';
COMMENT ON COLUMN apps.access_token_hash IS '应用访问令牌 SHA-256 哈希（auth_mode=token 时有效）';
COMMENT ON COLUMN apps.data_token_hash   IS '应用内置数据 API 专属令牌 SHA-256 哈希';
COMMENT ON COLUMN apps.enable_postgres   IS '是否开启独立 PostgreSQL Schema';
COMMENT ON COLUMN apps.pg_schema_name    IS '自动分配的独立 PostgreSQL Schema 名称';
COMMENT ON COLUMN apps.pg_dsn_cipher     IS '加密存储的独立 PostgreSQL 连接串（AES-256-GCM）';
COMMENT ON COLUMN apps.scale_config_json IS '扩缩容与资源上限配置（JSONB）';
COMMENT ON COLUMN apps.rate_limit_qps    IS '网关入口默认 QPS 限流阈值';
COMMENT ON COLUMN apps.status            IS '应用当前状态：created / deploying / sleeping / running / error';
COMMENT ON COLUMN apps.created_at        IS '创建时间';
COMMENT ON COLUMN apps.updated_at        IS '更新时间';
COMMENT ON COLUMN apps.deleted_at        IS '软删除时间';

CREATE UNIQUE INDEX uk_apps_ws_slug_active ON apps (workspace_id, slug) WHERE deleted_at IS NULL;
CREATE INDEX        idx_apps_pool          ON apps (pool_id);
CREATE INDEX        idx_apps_node          ON apps (assigned_node_id);

CREATE TABLE app_releases (
    id              BIGSERIAL    PRIMARY KEY,
    app_id          BIGINT       NOT NULL REFERENCES apps(id),
    version_no      INTEGER      NOT NULL,
    mode            VARCHAR(16)  NOT NULL,
    artifact_path   VARCHAR(255) NOT NULL DEFAULT '',
    artifact_sha256 CHAR(64)     NOT NULL DEFAULT '',
    deps_hash       CHAR(64)     NOT NULL DEFAULT '',
    entry_point     VARCHAR(128) NOT NULL DEFAULT '',
    image_ref       VARCHAR(255) NOT NULL DEFAULT '',
    container_port  INTEGER      NOT NULL DEFAULT 8080,
    status          VARCHAR(32)  NOT NULL DEFAULT 'pending',
    build_logs      TEXT         NOT NULL DEFAULT '',
    note            VARCHAR(255) NOT NULL DEFAULT '',
    created_by      BIGINT       NOT NULL REFERENCES users(id),
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE  app_releases                 IS '应用发布版本历史表';
COMMENT ON COLUMN app_releases.id              IS '发布版本主键 ID';
COMMENT ON COLUMN app_releases.app_id          IS '所属应用 ID';
COMMENT ON COLUMN app_releases.version_no      IS '应用内递增版本号';
COMMENT ON COLUMN app_releases.mode            IS '本次发布轨道：code / image';
COMMENT ON COLUMN app_releases.artifact_path   IS '代码包相对路径（位于 Hub 本地持久化卷）';
COMMENT ON COLUMN app_releases.artifact_sha256 IS '代码包内容 SHA-256 校验值';
COMMENT ON COLUMN app_releases.deps_hash       IS '依赖清单规范化哈希（用于命中节点缓存）';
COMMENT ON COLUMN app_releases.entry_point     IS '热加载代码入口文件';
COMMENT ON COLUMN app_releases.image_ref       IS '自定义容器镜像地址';
COMMENT ON COLUMN app_releases.container_port  IS '容器监听端口';
COMMENT ON COLUMN app_releases.status          IS '发布状态：pending / building_deps / active / superseded / failed';
COMMENT ON COLUMN app_releases.build_logs      IS '装包或发布阶段摘要日志';
COMMENT ON COLUMN app_releases.note            IS '发布备注说明';
COMMENT ON COLUMN app_releases.created_by      IS '发布操作人用户 ID';
COMMENT ON COLUMN app_releases.created_at      IS '创建时间';
COMMENT ON COLUMN app_releases.updated_at      IS '更新时间';

CREATE UNIQUE INDEX uk_app_releases_version  ON app_releases (app_id, version_no);
CREATE INDEX        idx_app_releases_app_crt ON app_releases (app_id, created_at DESC);

CREATE TABLE app_envs (
    id              BIGSERIAL    PRIMARY KEY,
    app_id          BIGINT       NOT NULL REFERENCES apps(id),
    env_key         VARCHAR(128) NOT NULL,
    env_value_cipher TEXT        NOT NULL,
    is_secret       BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE  app_envs                  IS '应用加密环境变量表';
COMMENT ON COLUMN app_envs.id               IS '环境变量主键 ID';
COMMENT ON COLUMN app_envs.app_id           IS '所属应用 ID';
COMMENT ON COLUMN app_envs.env_key          IS '环境变量键名';
COMMENT ON COLUMN app_envs.env_value_cipher IS '环境变量密文值（AES-256-GCM）';
COMMENT ON COLUMN app_envs.is_secret        IS '是否敏感变量（为真时永不回显明文）';
COMMENT ON COLUMN app_envs.created_at       IS '创建时间';
COMMENT ON COLUMN app_envs.updated_at       IS '更新时间';

CREATE UNIQUE INDEX uk_app_envs_key ON app_envs (app_id, env_key);

-- ============================================================================
-- 四、内置轻量数据层域
-- ============================================================================

CREATE TABLE app_kv (
    app_id     BIGINT       NOT NULL REFERENCES apps(id),
    kv_key     VARCHAR(255) NOT NULL,
    kv_value   JSONB        NOT NULL,
    expires_at TIMESTAMPTZ  NULL,
    created_at TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    PRIMARY KEY (app_id, kv_key)
);

COMMENT ON TABLE  app_kv            IS '应用内置 KV 键值存储表';
COMMENT ON COLUMN app_kv.app_id     IS '所属应用 ID（强隔离命名空间）';
COMMENT ON COLUMN app_kv.kv_key     IS '键名（支持按前缀查询）';
COMMENT ON COLUMN app_kv.kv_value   IS 'JSONB 格式键值内容';
COMMENT ON COLUMN app_kv.expires_at IS '过期时间（NULL 表示永不过期）';
COMMENT ON COLUMN app_kv.created_at IS '创建时间';
COMMENT ON COLUMN app_kv.updated_at IS '更新时间';

CREATE INDEX idx_app_kv_prefix  ON app_kv (app_id, kv_key varchar_pattern_ops);
CREATE INDEX idx_app_kv_expires ON app_kv (expires_at) WHERE expires_at IS NOT NULL;

CREATE TABLE app_collection_items (
    id              BIGSERIAL   PRIMARY KEY,
    app_id          BIGINT      NOT NULL REFERENCES apps(id),
    collection_name VARCHAR(64) NOT NULL,
    doc             JSONB       NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE  app_collection_items                 IS '应用内置轻量集合/文档表';
COMMENT ON COLUMN app_collection_items.id              IS '文档主键 ID';
COMMENT ON COLUMN app_collection_items.app_id          IS '所属应用 ID（强隔离命名空间）';
COMMENT ON COLUMN app_collection_items.collection_name IS '集合/表名称';
COMMENT ON COLUMN app_collection_items.doc             IS '文档 JSONB 数据内容';
COMMENT ON COLUMN app_collection_items.created_at      IS '创建时间';
COMMENT ON COLUMN app_collection_items.updated_at      IS '更新时间';

CREATE INDEX idx_app_col_items_list ON app_collection_items (app_id, collection_name, id DESC);
CREATE INDEX idx_app_col_items_doc  ON app_collection_items USING GIN (doc jsonb_path_ops);
