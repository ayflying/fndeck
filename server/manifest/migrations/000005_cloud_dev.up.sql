-- fndeck 000005 迁移：新增应用级云存储、前端静态网页托管与监控计费主动告警域（4 张表）

-- =====================================================================
-- 1. app_files（应用级云存储文件元数据表）
-- =====================================================================
CREATE TABLE app_files (
    id           BIGSERIAL    PRIMARY KEY,
    app_id       BIGINT       NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    file_path    VARCHAR(512) NOT NULL,
    storage_key  VARCHAR(600) NOT NULL,
    content_type VARCHAR(128) NOT NULL DEFAULT 'application/octet-stream',
    size_bytes   BIGINT       NOT NULL DEFAULT 0,
    sha256       CHAR(64)     NOT NULL DEFAULT '',
    is_public    BOOLEAN      NOT NULL DEFAULT FALSE,
    created_at   TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at   TIMESTAMPTZ  NULL
);

CREATE UNIQUE INDEX uk_app_files_app_path_active ON app_files (app_id, file_path) WHERE deleted_at IS NULL;
CREATE INDEX        idx_app_files_app_id         ON app_files (app_id);

COMMENT ON TABLE  app_files              IS '应用级云存储文件元数据表（底层对象隔离存储在 S3 兼容存储或本地卷）';
COMMENT ON COLUMN app_files.id           IS '文件记录主键 ID';
COMMENT ON COLUMN app_files.app_id       IS '归属应用 ID（强隔离命名空间）';
COMMENT ON COLUMN app_files.file_path    IS '应用内规范化相对路径（如 images/avatar.png，不含前导斜杠）';
COMMENT ON COLUMN app_files.storage_key  IS '底层对象存储或本地卷实际相对键名';
COMMENT ON COLUMN app_files.content_type IS '文件 MIME 内容类型';
COMMENT ON COLUMN app_files.size_bytes   IS '文件字节大小';
COMMENT ON COLUMN app_files.sha256       IS '文件内容 SHA-256 校验值';
COMMENT ON COLUMN app_files.is_public    IS '是否允许免鉴权公开直链访问';
COMMENT ON COLUMN app_files.created_at   IS '创建时间';
COMMENT ON COLUMN app_files.updated_at   IS '更新时间';
COMMENT ON COLUMN app_files.deleted_at   IS '软删除时间';

-- =====================================================================
-- 2. app_static_sites（前端静态网页托管版本表）
-- =====================================================================
CREATE TABLE app_static_sites (
    id             BIGSERIAL    PRIMARY KEY,
    app_id         BIGINT       NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    version_no     INTEGER      NOT NULL,
    storage_prefix VARCHAR(255) NOT NULL,
    file_count     INTEGER      NOT NULL DEFAULT 0,
    total_bytes    BIGINT       NOT NULL DEFAULT 0,
    spa_fallback   BOOLEAN      NOT NULL DEFAULT TRUE,
    manifest_json  JSONB        NOT NULL DEFAULT '{}'::jsonb,
    is_active      BOOLEAN      NOT NULL DEFAULT FALSE,
    note           VARCHAR(255) NOT NULL DEFAULT '',
    created_by     BIGINT       NOT NULL DEFAULT 0,
    created_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX uk_app_static_sites_app_version ON app_static_sites (app_id, version_no);
CREATE INDEX        idx_app_static_sites_app_active ON app_static_sites (app_id, is_active);

COMMENT ON TABLE  app_static_sites                IS '前端静态网页托管版本表（支持纯静态应用与云函数同域混合部署）';
COMMENT ON COLUMN app_static_sites.id             IS '静态版本主键 ID';
COMMENT ON COLUMN app_static_sites.app_id         IS '归属应用 ID';
COMMENT ON COLUMN app_static_sites.version_no     IS '应用内递增静态版本号（1, 2, 3...）';
COMMENT ON COLUMN app_static_sites.storage_prefix IS '底层静态文件集合存储前缀（如 static/app_1/v1）';
COMMENT ON COLUMN app_static_sites.file_count     IS '本版本包含的静态文件总数';
COMMENT ON COLUMN app_static_sites.total_bytes    IS '本版本静态资源总字节数';
COMMENT ON COLUMN app_static_sites.spa_fallback   IS '未命中路径时是否自动回退至 index.html（适配单页应用路由）';
COMMENT ON COLUMN app_static_sites.manifest_json  IS '文件路径到元信息（size/content_type/storage_key）的索引映射 JSON';
COMMENT ON COLUMN app_static_sites.is_active      IS '是否为当前生效对外服务的静态版本';
COMMENT ON COLUMN app_static_sites.note           IS '本次静态发布备注';
COMMENT ON COLUMN app_static_sites.created_by     IS '发布操作人用户 ID';
COMMENT ON COLUMN app_static_sites.created_at     IS '创建时间';
COMMENT ON COLUMN app_static_sites.updated_at     IS '更新时间';

-- =====================================================================
-- 3. alert_channels（监控与计费主动告警渠道表）
-- =====================================================================
CREATE TABLE alert_channels (
    id                BIGSERIAL    PRIMARY KEY,
    user_id           BIGINT       NOT NULL DEFAULT 0,
    name              VARCHAR(64)  NOT NULL,
    channel_type      VARCHAR(32)  NOT NULL DEFAULT 'webhook',
    webhook_url       VARCHAR(512) NOT NULL,
    headers_cipher    TEXT         NOT NULL DEFAULT '',
    events_json       JSONB        NOT NULL DEFAULT '[]'::jsonb,
    low_balance_micro BIGINT       NOT NULL DEFAULT 0,
    cooldown_minutes  INTEGER      NOT NULL DEFAULT 15,
    enabled           BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at        TIMESTAMPTZ  NULL
);

CREATE INDEX idx_alert_channels_user_enabled ON alert_channels (user_id, enabled) WHERE deleted_at IS NULL;

COMMENT ON TABLE  alert_channels                   IS '监控与计费主动告警渠道表（user_id=0 表示平台级全局告警，>0 表示个人账号告警）';
COMMENT ON COLUMN alert_channels.id                IS '告警渠道主键 ID';
COMMENT ON COLUMN alert_channels.user_id           IS '所属用户 ID（0 表示平台超管全局渠道）';
COMMENT ON COLUMN alert_channels.name              IS '渠道备注名称';
COMMENT ON COLUMN alert_channels.channel_type      IS '推送格式类型：webhook（标准 JSON）/ markdown（群机器人 Markdown 文本）';
COMMENT ON COLUMN alert_channels.webhook_url       IS '目标 Webhook 接收地址（HTTPS/HTTP）';
COMMENT ON COLUMN alert_channels.headers_cipher    IS 'AES-256-GCM 加密的自定义 HTTP 请求头 JSON';
COMMENT ON COLUMN alert_channels.events_json       IS '订阅的告警事件类型数组 JSON';
COMMENT ON COLUMN alert_channels.low_balance_micro IS '低余额预警阈值（微元，0 表示不启用低余额预警）';
COMMENT ON COLUMN alert_channels.cooldown_minutes  IS '同事件同资源告警冷却时间（分钟，防止告警风暴）';
COMMENT ON COLUMN alert_channels.enabled           IS '是否启用该告警渠道';
COMMENT ON COLUMN alert_channels.created_at        IS '创建时间';
COMMENT ON COLUMN alert_channels.updated_at        IS '更新时间';
COMMENT ON COLUMN alert_channels.deleted_at        IS '软删除时间';

-- =====================================================================
-- 4. alert_events（告警触发与投递审计历史表）
-- =====================================================================
CREATE TABLE alert_events (
    id              BIGSERIAL    PRIMARY KEY,
    user_id         BIGINT       NOT NULL DEFAULT 0,
    channel_id      BIGINT       NOT NULL DEFAULT 0,
    channel_name    VARCHAR(64)  NOT NULL DEFAULT '',
    event_type      VARCHAR(64)  NOT NULL,
    severity        VARCHAR(16)  NOT NULL DEFAULT 'warning',
    title           VARCHAR(128) NOT NULL,
    content         TEXT         NOT NULL DEFAULT '',
    resource_id     VARCHAR(128) NOT NULL DEFAULT '',
    delivery_status VARCHAR(16)  NOT NULL DEFAULT 'sent',
    http_status     INTEGER      NOT NULL DEFAULT 0,
    error_message   TEXT         NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_alert_events_user_created ON alert_events (user_id, id DESC);
CREATE INDEX idx_alert_events_event_type   ON alert_events (event_type, created_at DESC);

COMMENT ON TABLE  alert_events                 IS '告警触发与 Webhook 投递审计历史表（只追加记录）';
COMMENT ON COLUMN alert_events.id              IS '告警记录主键 ID';
COMMENT ON COLUMN alert_events.user_id         IS '归属用户 ID（0 表示平台级告警）';
COMMENT ON COLUMN alert_events.channel_id      IS '命中的告警渠道 ID';
COMMENT ON COLUMN alert_events.channel_name    IS '命中渠道名称快照';
COMMENT ON COLUMN alert_events.event_type      IS '事件类型标识（如 billing.overdue / node.offline / cron.failed）';
COMMENT ON COLUMN alert_events.severity        IS '严重级别：info / warning / critical';
COMMENT ON COLUMN alert_events.title           IS '告警标题';
COMMENT ON COLUMN alert_events.content         IS '告警详情正文';
COMMENT ON COLUMN alert_events.resource_id     IS '关联资源标识（如 app/node/user）';
COMMENT ON COLUMN alert_events.delivery_status IS '投递状态：sent / failed';
COMMENT ON COLUMN alert_events.http_status     IS '目标 Webhook 返回的 HTTP 状态码';
COMMENT ON COLUMN alert_events.error_message   IS '投递失败原因摘要（成功为空）';
COMMENT ON COLUMN alert_events.created_at      IS '触发时间';
