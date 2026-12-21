-- 000006_data_pools.up.sql
-- 引入平台级 PG / Redis 数据资源池与数据节点实例表，将用户业务数据层与 Hub 控制面主库彻底解耦。

CREATE TABLE IF NOT EXISTS data_pools (
    id                 BIGSERIAL    PRIMARY KEY,
    slug               VARCHAR(64)  NOT NULL,
    name               VARCHAR(128) NOT NULL,
    engine_type        VARCHAR(16)  NOT NULL,
    visibility         VARCHAR(16)  NOT NULL DEFAULT 'public',
    allowed_workspaces TEXT         NOT NULL DEFAULT '[]',
    is_default         BOOLEAN      NOT NULL DEFAULT FALSE,
    note               VARCHAR(255) NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at         TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_data_pools_slug_active
    ON data_pools (slug)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_data_pools_engine_active
    ON data_pools (engine_type)
    WHERE deleted_at IS NULL;

COMMENT ON TABLE  data_pools                    IS '数据资源池表（统一管理 PostgreSQL 与 Redis 用户数据池，与 Hub 主系统库隔离）';
COMMENT ON COLUMN data_pools.id                 IS '数据池主键 ID';
COMMENT ON COLUMN data_pools.slug               IS '数据池唯一短名标识（如 nas-pg、lan-redis）';
COMMENT ON COLUMN data_pools.name               IS '数据池显示名称';
COMMENT ON COLUMN data_pools.engine_type        IS '底层引擎类型：pg / redis';
COMMENT ON COLUMN data_pools.visibility         IS '可见范围：public / whitelist / admin_only';
COMMENT ON COLUMN data_pools.allowed_workspaces IS '白名单工作空间 ID 列表（JSON 数组）';
COMMENT ON COLUMN data_pools.is_default         IS '是否为该引擎的平台默认数据池';
COMMENT ON COLUMN data_pools.note               IS '数据池备注说明';
COMMENT ON COLUMN data_pools.created_at         IS '创建时间';
COMMENT ON COLUMN data_pools.updated_at         IS '更新时间';
COMMENT ON COLUMN data_pools.deleted_at         IS '软删除时间';

CREATE TABLE IF NOT EXISTS data_nodes (
    id               BIGSERIAL    PRIMARY KEY,
    pool_id          BIGINT       NOT NULL REFERENCES data_pools(id),
    name             VARCHAR(64)  NOT NULL,
    engine_type      VARCHAR(16)  NOT NULL,
    mode             VARCHAR(24)  NOT NULL DEFAULT 'standalone',
    dsn_cipher       TEXT         NOT NULL,
    read_dsn_cipher  TEXT         NOT NULL DEFAULT '',
    extra_json       TEXT         NOT NULL DEFAULT '{}',
    endpoint_preview VARCHAR(160) NOT NULL DEFAULT '',
    status           VARCHAR(16)  NOT NULL DEFAULT 'online',
    last_check_at    TIMESTAMPTZ,
    last_error       VARCHAR(255) NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at       TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_data_nodes_pool_active
    ON data_nodes (pool_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_data_nodes_engine_status
    ON data_nodes (engine_type, status)
    WHERE deleted_at IS NULL;

COMMENT ON TABLE  data_nodes                  IS '数据节点实例表（归属指定数据池，敏感连接串采用 AES-256-GCM 加密存储）';
COMMENT ON COLUMN data_nodes.id               IS '数据节点主键 ID';
COMMENT ON COLUMN data_nodes.pool_id          IS '归属数据池 ID';
COMMENT ON COLUMN data_nodes.name             IS '数据节点名称（如 pg-243-01、redis-kv-01）';
COMMENT ON COLUMN data_nodes.engine_type      IS '引擎类型：pg / redis';
COMMENT ON COLUMN data_nodes.mode             IS '部署形态：standalone / primary_replica / sentinel / cluster';
COMMENT ON COLUMN data_nodes.dsn_cipher       IS '主库或集群连接串 AES-256-GCM 密文';
COMMENT ON COLUMN data_nodes.read_dsn_cipher  IS '可选只读副本连接串 AES-256-GCM 密文（PG 读写分离）';
COMMENT ON COLUMN data_nodes.extra_json       IS '扩展配置 JSON（如 Redis Sentinel master_name 等）';
COMMENT ON COLUMN data_nodes.endpoint_preview IS '脱敏后的主机端口摘要（绝不含密码，仅用于界面展示）';
COMMENT ON COLUMN data_nodes.status           IS '节点状态：online / offline / draining';
COMMENT ON COLUMN data_nodes.last_check_at    IS '最近一次连通性探测时间';
COMMENT ON COLUMN data_nodes.last_error       IS '最近一次探测失败摘要';
COMMENT ON COLUMN data_nodes.created_at       IS '创建时间';
COMMENT ON COLUMN data_nodes.updated_at       IS '更新时间';
COMMENT ON COLUMN data_nodes.deleted_at       IS '软删除时间';

-- 计算池支持绑定默认亲和的 PG 与 Redis 数据池
ALTER TABLE node_pools
    ADD COLUMN IF NOT EXISTS default_pg_pool_id    BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS default_redis_pool_id BIGINT NOT NULL DEFAULT 0;

COMMENT ON COLUMN node_pools.default_pg_pool_id    IS '默认关联的 PG 数据池 ID（0 表示跟随平台默认 PG 池）';
COMMENT ON COLUMN node_pools.default_redis_pool_id IS '默认关联的 Redis 数据池 ID（0 表示跟随平台默认 Redis 池）';

-- 应用表记录实际绑定的 PG 与 Redis 数据节点 ID，实现精准路由与计费采样
ALTER TABLE apps
    ADD COLUMN IF NOT EXISTS pg_node_id    BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS redis_node_id BIGINT NOT NULL DEFAULT 0;

COMMENT ON COLUMN apps.pg_node_id    IS '应用独立 Schema 所在的 PG 数据节点 ID（0 表示沿用主库或环境变量池）';
COMMENT ON COLUMN apps.redis_node_id IS '应用 KV 缓存所在的 Redis 数据节点 ID（0 表示沿用默认或系统 Redis）';
