-- fndeck 000003 迁移：新增应用自定义域名表、定时任务触发器（Cron）表与平台审计日志表

-- =====================================================================
-- 1. app_domains（应用自定义独立域名表）
-- =====================================================================
CREATE TABLE app_domains (
    id           BIGSERIAL    PRIMARY KEY,
    app_id       BIGINT       NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    domain       VARCHAR(255) NOT NULL,
    enabled      BOOLEAN      NOT NULL DEFAULT TRUE,
    verify_token VARCHAR(64)  NOT NULL DEFAULT '',
    verified_at  TIMESTAMPTZ  NULL,
    note         VARCHAR(255) NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at   TIMESTAMPTZ  NULL
);

CREATE UNIQUE INDEX uk_app_domains_domain_active ON app_domains (domain) WHERE deleted_at IS NULL;
CREATE INDEX idx_app_domains_app_id              ON app_domains (app_id);

COMMENT ON TABLE  app_domains              IS '应用自定义独立域名绑定表（支持网关按 Host 精准路由至对应应用）';
COMMENT ON COLUMN app_domains.id           IS '域名绑定主键 ID';
COMMENT ON COLUMN app_domains.app_id       IS '归属应用 ID';
COMMENT ON COLUMN app_domains.domain       IS '规范化小写完整域名（如 api.example.com），全局未删除唯一';
COMMENT ON COLUMN app_domains.enabled      IS '是否启用该自定义域名路由';
COMMENT ON COLUMN app_domains.verify_token IS '可选 DNS TXT 校验令牌';
COMMENT ON COLUMN app_domains.verified_at  IS '最近一次域名连通或归属校验通过时间';
COMMENT ON COLUMN app_domains.note         IS '备注说明';
COMMENT ON COLUMN app_domains.created_at   IS '创建时间';
COMMENT ON COLUMN app_domains.updated_at   IS '更新时间';
COMMENT ON COLUMN app_domains.deleted_at   IS '软删除时间';

-- =====================================================================
-- 2. app_crons（应用定时任务触发器表）
-- =====================================================================
CREATE TABLE app_crons (
    id               BIGSERIAL    PRIMARY KEY,
    app_id           BIGINT       NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    name             VARCHAR(64)  NOT NULL,
    schedule         VARCHAR(64)  NOT NULL,
    timezone         VARCHAR(64)  NOT NULL DEFAULT 'Asia/Shanghai',
    http_method      VARCHAR(10)  NOT NULL DEFAULT 'POST',
    target_path      VARCHAR(255) NOT NULL DEFAULT '/',
    payload_json     TEXT         NOT NULL DEFAULT '',
    enabled          BOOLEAN      NOT NULL DEFAULT TRUE,
    last_run_at      TIMESTAMPTZ  NULL,
    last_status_code INTEGER      NOT NULL DEFAULT 0,
    last_duration_ms INTEGER      NOT NULL DEFAULT 0,
    last_error       TEXT         NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at       TIMESTAMPTZ  NULL
);

CREATE UNIQUE INDEX uk_app_crons_app_name_active ON app_crons (app_id, name) WHERE deleted_at IS NULL;
CREATE INDEX idx_app_crons_enabled               ON app_crons (enabled) WHERE deleted_at IS NULL;

COMMENT ON TABLE  app_crons                  IS '应用定时任务触发器表（标准 5 段 Cron 表达式定时 HTTP 唤醒并调用函数）';
COMMENT ON COLUMN app_crons.id               IS '定时任务主键 ID';
COMMENT ON COLUMN app_crons.app_id           IS '归属应用 ID';
COMMENT ON COLUMN app_crons.name             IS '任务名称（同一应用内未删除唯一）';
COMMENT ON COLUMN app_crons.schedule         IS '标准 5 段 Cron 表达式（分 时 日 月 周，如 */5 * * * *）';
COMMENT ON COLUMN app_crons.timezone         IS '调度时区（默认 Asia/Shanghai）';
COMMENT ON COLUMN app_crons.http_method      IS '触发 HTTP 方法（GET/POST/PUT/DELETE）';
COMMENT ON COLUMN app_crons.target_path      IS '触发相对路径（如 /cron/sync）';
COMMENT ON COLUMN app_crons.payload_json     IS '可选 JSON 请求体（仅非 GET 请求发送）';
COMMENT ON COLUMN app_crons.enabled          IS '是否启用该定时任务';
COMMENT ON COLUMN app_crons.last_run_at      IS '最近一次触发时间';
COMMENT ON COLUMN app_crons.last_status_code IS '最近一次触发返回的 HTTP 状态码';
COMMENT ON COLUMN app_crons.last_duration_ms IS '最近一次触发耗时（毫秒）';
COMMENT ON COLUMN app_crons.last_error       IS '最近一次触发错误信息（成功为空）';
COMMENT ON COLUMN app_crons.created_at       IS '创建时间';
COMMENT ON COLUMN app_crons.updated_at       IS '更新时间';
COMMENT ON COLUMN app_crons.deleted_at       IS '软删除时间';

-- =====================================================================
-- 3. audit_logs（平台关键操作审计日志表）
-- =====================================================================
CREATE TABLE audit_logs (
    id             BIGSERIAL    PRIMARY KEY,
    actor_user_id  BIGINT       NULL REFERENCES users(id) ON DELETE SET NULL,
    actor_username VARCHAR(64)  NOT NULL DEFAULT '',
    action         VARCHAR(64)  NOT NULL,
    resource_type  VARCHAR(32)  NOT NULL DEFAULT '',
    resource_id    VARCHAR(128) NOT NULL DEFAULT '',
    detail_json    JSONB        NOT NULL DEFAULT '{}'::jsonb,
    client_ip      VARCHAR(64)  NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_audit_logs_created_at ON audit_logs (created_at DESC);
CREATE INDEX idx_audit_logs_action     ON audit_logs (action);
CREATE INDEX idx_audit_logs_actor      ON audit_logs (actor_user_id);

COMMENT ON TABLE  audit_logs                IS '平台关键操作审计日志表（只追加脱敏摘要，严禁记录明文密钥）';
COMMENT ON COLUMN audit_logs.id             IS '审计记录主键 ID';
COMMENT ON COLUMN audit_logs.actor_user_id  IS '操作人用户 ID（系统或已删用户可为空）';
COMMENT ON COLUMN audit_logs.actor_username IS '操作人用户名快照';
COMMENT ON COLUMN audit_logs.action         IS '操作事件标识（如 app.create、app.deploy_code、settings.otlp.save）';
COMMENT ON COLUMN audit_logs.resource_type  IS '目标资源类型（app/domain/cron/node/pool/user/group/settings）';
COMMENT ON COLUMN audit_logs.resource_id    IS '目标资源人类可读标识（如 admin/hello-docker）';
COMMENT ON COLUMN audit_logs.detail_json    IS '脱敏后的操作上下文详情 JSON';
COMMENT ON COLUMN audit_logs.client_ip      IS '发起请求的客户端 IP';
COMMENT ON COLUMN audit_logs.created_at     IS '操作发生时间';
