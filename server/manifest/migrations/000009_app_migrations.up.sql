-- fndeck 000009 迁移：新增应用跨节点池异步迁移任务表（支持持久化状态机、自动重试、失败回退与 Hub 重启自愈）

CREATE TABLE IF NOT EXISTS app_migrations (
    id                      BIGSERIAL    PRIMARY KEY,
    app_id                  BIGINT       NOT NULL,
    workspace_id            BIGINT       NOT NULL,
    operator_user_id        BIGINT       NOT NULL DEFAULT 0,
    source_pool_id          BIGINT       NOT NULL DEFAULT 0,
    target_pool_id          BIGINT       NOT NULL DEFAULT 0,
    source_pool_slug        VARCHAR(64)  NOT NULL DEFAULT '',
    target_pool_slug        VARCHAR(64)  NOT NULL DEFAULT '',
    source_node_id          BIGINT       NOT NULL DEFAULT 0,
    target_node_id          BIGINT       NOT NULL DEFAULT 0,
    source_pg_node_id       BIGINT       NOT NULL DEFAULT 0,
    target_pg_node_id       BIGINT       NOT NULL DEFAULT 0,
    source_redis_node_id    BIGINT       NOT NULL DEFAULT 0,
    target_redis_node_id    BIGINT       NOT NULL DEFAULT 0,
    source_status           VARCHAR(32)  NOT NULL DEFAULT 'created',
    source_scale_config_json TEXT        NOT NULL DEFAULT '{}',
    migrate_pg              BOOLEAN      NOT NULL DEFAULT FALSE,
    migrate_redis           BOOLEAN      NOT NULL DEFAULT FALSE,
    data_frozen             BOOLEAN      NOT NULL DEFAULT FALSE,
    status                  VARCHAR(32)  NOT NULL DEFAULT 'running',
    stage                   VARCHAR(32)  NOT NULL DEFAULT 'preflight',
    progress                SMALLINT     NOT NULL DEFAULT 0,
    retry_count             SMALLINT     NOT NULL DEFAULT 0,
    max_retries             SMALLINT     NOT NULL DEFAULT 3,
    error_message           TEXT         NOT NULL DEFAULT '',
    logs_text               TEXT         NOT NULL DEFAULT '',
    started_at              TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    finished_at             TIMESTAMPTZ  NULL,
    created_at              TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_app_migrations_app_id ON app_migrations (app_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_app_migrations_status ON app_migrations (status);
-- 同一应用同一时刻仅允许存在一条 running 迁移任务，数据库层兜底防并发重入
CREATE UNIQUE INDEX IF NOT EXISTS uk_app_migrations_running ON app_migrations (app_id) WHERE status = 'running';

COMMENT ON TABLE  app_migrations                          IS '应用跨节点池迁移任务与进度审计表';
COMMENT ON COLUMN app_migrations.id                       IS '迁移任务主键 ID';
COMMENT ON COLUMN app_migrations.app_id                   IS '待迁移应用 ID';
COMMENT ON COLUMN app_migrations.workspace_id             IS '所属工作空间 ID';
COMMENT ON COLUMN app_migrations.operator_user_id         IS '发起迁移的操作用户 ID';
COMMENT ON COLUMN app_migrations.source_pool_id           IS '源计算节点池 ID';
COMMENT ON COLUMN app_migrations.target_pool_id           IS '目标计算节点池 ID';
COMMENT ON COLUMN app_migrations.source_pool_slug         IS '源计算节点池标识';
COMMENT ON COLUMN app_migrations.target_pool_slug         IS '目标计算节点池标识';
COMMENT ON COLUMN app_migrations.source_node_id           IS '源执行节点 ID';
COMMENT ON COLUMN app_migrations.target_node_id           IS '目标执行节点 ID';
COMMENT ON COLUMN app_migrations.source_pg_node_id        IS '源 PG 数据节点 ID（0 表示平台主库或未开通）';
COMMENT ON COLUMN app_migrations.target_pg_node_id        IS '目标 PG 数据节点 ID（0 表示平台主库或未开通）';
COMMENT ON COLUMN app_migrations.source_redis_node_id     IS '源 Redis 数据节点 ID（0 表示默认/系统 Redis）';
COMMENT ON COLUMN app_migrations.target_redis_node_id     IS '目标 Redis 数据节点 ID（0 表示默认/系统 Redis）';
COMMENT ON COLUMN app_migrations.source_status            IS '迁移前应用运行状态快照（用于失败回退恢复）';
COMMENT ON COLUMN app_migrations.source_scale_config_json IS '迁移前扩缩容配置快照 JSON（用于失败回退恢复）';
COMMENT ON COLUMN app_migrations.migrate_pg               IS '是否需要跨 PG 实例搬迁独立 Schema 数据';
COMMENT ON COLUMN app_migrations.migrate_redis            IS '是否需要跨 Redis 实例搬迁 KV 数据';
COMMENT ON COLUMN app_migrations.data_frozen              IS '当前是否处于数据写入冻结窗口（纯算力迁移为 false 实现零停机）';
COMMENT ON COLUMN app_migrations.status                   IS '迁移总状态：running / succeeded / rolled_back / failed';
COMMENT ON COLUMN app_migrations.stage                    IS '当前执行阶段：preflight / migrate_pg / migrate_redis / deploy_target / cutover / cleanup / rolling_back / done';
COMMENT ON COLUMN app_migrations.progress                 IS '迁移进度百分比（0-100）';
COMMENT ON COLUMN app_migrations.retry_count              IS '本次迁移累计自动重试次数';
COMMENT ON COLUMN app_migrations.max_retries              IS '单阶段最大自动重试次数';
COMMENT ON COLUMN app_migrations.error_message            IS '失败或触发自动回退的错误原因';
COMMENT ON COLUMN app_migrations.logs_text                IS '迁移阶段时间线与重试/回退日志文本';
COMMENT ON COLUMN app_migrations.started_at               IS '迁移任务开始时间';
COMMENT ON COLUMN app_migrations.finished_at              IS '迁移任务结束时间';
COMMENT ON COLUMN app_migrations.created_at               IS '记录创建时间';
COMMENT ON COLUMN app_migrations.updated_at               IS '记录最后更新时间';
