-- fndeck 000011 迁移：新增包月套餐模板表（billing_plans）与个人账号套餐订阅表（user_subscriptions），并预置 6 档标准套餐模板

CREATE TABLE IF NOT EXISTS billing_plans (
    id                               BIGSERIAL        PRIMARY KEY,
    code                             VARCHAR(32)      NOT NULL,
    name                             VARCHAR(64)      NOT NULL,
    description                      VARCHAR(255)     NOT NULL DEFAULT '',
    price_month_micro                BIGINT           NOT NULL DEFAULT 0,
    sort_order                       INTEGER          NOT NULL DEFAULT 0,
    is_public                        BOOLEAN          NOT NULL DEFAULT TRUE,
    is_enabled                       BOOLEAN          NOT NULL DEFAULT TRUE,
    quota_monthly_gbs                DOUBLE PRECISION NOT NULL DEFAULT 0,
    quota_monthly_invocations        BIGINT           NOT NULL DEFAULT 0,
    quota_monthly_fn_egress_mb       BIGINT           NOT NULL DEFAULT 0,
    quota_db_storage_mb              BIGINT           NOT NULL DEFAULT 0,
    quota_daily_ru                   BIGINT           NOT NULL DEFAULT 0,
    quota_daily_wu                   BIGINT           NOT NULL DEFAULT 0,
    quota_db_collections             INTEGER          NOT NULL DEFAULT 0,
    quota_db_indexes                 INTEGER          NOT NULL DEFAULT 0,
    quota_cloud_storage_mb           BIGINT           NOT NULL DEFAULT 0,
    quota_monthly_storage_download_ops BIGINT         NOT NULL DEFAULT 0,
    quota_monthly_storage_upload_ops BIGINT           NOT NULL DEFAULT 0,
    quota_monthly_storage_egress_mb  BIGINT           NOT NULL DEFAULT 0,
    quota_static_storage_mb          BIGINT           NOT NULL DEFAULT 0,
    quota_monthly_static_egress_mb   BIGINT           NOT NULL DEFAULT 0,
    created_at                       TIMESTAMPTZ      NOT NULL DEFAULT NOW(),
    updated_at                       TIMESTAMPTZ      NOT NULL DEFAULT NOW(),
    deleted_at                       TIMESTAMPTZ      NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_billing_plans_code_active
    ON billing_plans (code) WHERE deleted_at IS NULL;

COMMENT ON TABLE  billing_plans                                    IS '包月套餐模板表（账号级订阅，支持后台动态配置价格与十四项配额）';
COMMENT ON COLUMN billing_plans.id                                 IS '套餐模板主键 ID';
COMMENT ON COLUMN billing_plans.code                               IS '套餐唯一编码（free/basic/standard/pro/enterprise/flagship）';
COMMENT ON COLUMN billing_plans.name                               IS '套餐中文名称';
COMMENT ON COLUMN billing_plans.description                        IS '套餐定位与适用说明';
COMMENT ON COLUMN billing_plans.price_month_micro                  IS '包月售价（微元/月，1元=1,000,000微元，0 表示免费）';
COMMENT ON COLUMN billing_plans.sort_order                         IS '前端展示排序权重（升序）';
COMMENT ON COLUMN billing_plans.is_public                          IS '是否向普通用户公开展示并允许自助开通';
COMMENT ON COLUMN billing_plans.is_enabled                         IS '是否启用（关闭后不可新购或升配至此档）';
COMMENT ON COLUMN billing_plans.quota_monthly_gbs                  IS '套餐包含云函数月度资源使用量（GBs/月）';
COMMENT ON COLUMN billing_plans.quota_monthly_invocations          IS '套餐包含云函数月度调用次数（次/月）';
COMMENT ON COLUMN billing_plans.quota_monthly_fn_egress_mb         IS '套餐包含云函数月度出网流量（MB/月）';
COMMENT ON COLUMN billing_plans.quota_db_storage_mb                IS '套餐包含云数据库容量（MB）';
COMMENT ON COLUMN billing_plans.quota_daily_ru                     IS '套餐包含云数据库每日读操作量（RU/天）';
COMMENT ON COLUMN billing_plans.quota_daily_wu                     IS '套餐包含云数据库每日写操作量（WU/天）';
COMMENT ON COLUMN billing_plans.quota_db_collections               IS '套餐包含云数据库集合或数据表数量上限（个）';
COMMENT ON COLUMN billing_plans.quota_db_indexes                   IS '套餐包含云数据库索引数量上限（个）';
COMMENT ON COLUMN billing_plans.quota_cloud_storage_mb             IS '套餐包含内置云存储容量（MB）';
COMMENT ON COLUMN billing_plans.quota_monthly_storage_download_ops IS '套餐包含内置云存储月度下载操作次数（次/月）';
COMMENT ON COLUMN billing_plans.quota_monthly_storage_upload_ops   IS '套餐包含内置云存储月度上传操作次数（次/月）';
COMMENT ON COLUMN billing_plans.quota_monthly_storage_egress_mb    IS '套餐包含内置云存储月度出网流量（MB/月）';
COMMENT ON COLUMN billing_plans.quota_static_storage_mb            IS '套餐包含前端网页托管容量（MB）';
COMMENT ON COLUMN billing_plans.quota_monthly_static_egress_mb     IS '套餐包含前端网页托管月度出网流量（MB/月）';
COMMENT ON COLUMN billing_plans.created_at                         IS '创建时间';
COMMENT ON COLUMN billing_plans.updated_at                         IS '更新时间';
COMMENT ON COLUMN billing_plans.deleted_at                         IS '软删除时间';

CREATE TABLE IF NOT EXISTS user_subscriptions (
    id                  BIGSERIAL    PRIMARY KEY,
    user_id             BIGINT       NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    plan_id             BIGINT       NOT NULL REFERENCES billing_plans(id),
    plan_code           VARCHAR(32)  NOT NULL,
    plan_name           VARCHAR(64)  NOT NULL,
    status              VARCHAR(24)  NOT NULL DEFAULT 'active',
    period_start        TIMESTAMPTZ  NOT NULL,
    period_end          TIMESTAMPTZ  NOT NULL,
    overage_payg        BOOLEAN      NOT NULL DEFAULT TRUE,
    auto_renew          BOOLEAN      NOT NULL DEFAULT FALSE,
    paid_micro          BIGINT       NOT NULL DEFAULT 0,
    quota_snapshot_json JSONB        NOT NULL DEFAULT '{}'::jsonb,
    created_at          TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_user_subscriptions_active
    ON user_subscriptions (user_id) WHERE status = 'active';
CREATE INDEX IF NOT EXISTS idx_user_subscriptions_user_status
    ON user_subscriptions (user_id, status, period_end DESC);

COMMENT ON TABLE  user_subscriptions                     IS '个人账号包月套餐订阅记录表（单账号同一时刻最多生效 1 个套餐）';
COMMENT ON COLUMN user_subscriptions.id                  IS '订阅记录主键 ID';
COMMENT ON COLUMN user_subscriptions.user_id             IS '订阅所属个人用户 ID';
COMMENT ON COLUMN user_subscriptions.plan_id             IS '关联套餐模板 ID';
COMMENT ON COLUMN user_subscriptions.plan_code           IS '订阅时刻套餐编码快照';
COMMENT ON COLUMN user_subscriptions.plan_name           IS '订阅时刻套餐名称快照';
COMMENT ON COLUMN user_subscriptions.status              IS '订阅状态：active（生效中）/ expired（已到期）/ cancelled（已退订或升配替代）';
COMMENT ON COLUMN user_subscriptions.period_start        IS '当前套餐周期开始时间';
COMMENT ON COLUMN user_subscriptions.period_end          IS '当前套餐周期结束时间';
COMMENT ON COLUMN user_subscriptions.overage_payg        IS '超出套餐额度后是否自动转按量计费（false 时超额返回 429 拦截）';
COMMENT ON COLUMN user_subscriptions.auto_renew          IS '到期后是否自动续订';
COMMENT ON COLUMN user_subscriptions.paid_micro          IS '本次订阅实付金额（微元）';
COMMENT ON COLUMN user_subscriptions.quota_snapshot_json IS '订阅时刻锁定的十四项配额 JSON 快照';
COMMENT ON COLUMN user_subscriptions.created_at          IS '创建时间';
COMMENT ON COLUMN user_subscriptions.updated_at          IS '更新时间';

-- 预置 6 档标准包月套餐（免费版 / 基础版 / 标准版 / 专业版 / 企业版 / 旗舰版）
INSERT INTO billing_plans (
    code, name, description, price_month_micro, sort_order, is_public, is_enabled,
    quota_monthly_gbs, quota_monthly_invocations, quota_monthly_fn_egress_mb,
    quota_db_storage_mb, quota_daily_ru, quota_daily_wu, quota_db_collections, quota_db_indexes,
    quota_cloud_storage_mb, quota_monthly_storage_download_ops, quota_monthly_storage_upload_ops, quota_monthly_storage_egress_mb,
    quota_static_storage_mb, quota_monthly_static_egress_mb
) VALUES
    ('free',       '免费版', '适合个人学习、轻量原型与低频工具体验',         0,         10, TRUE, TRUE,
     1000,    15000,    1024,   2048,  500,     300,     100, 400, 5120,   2000,     1000,     1024,   5120,   1024),
    ('basic',      '基础版', '适合开发测试、个人项目与小型联机应用',         5000000,   20, TRUE, TRUE,
     10000,   150000,   1024,   2048,  50000,   30000,   100, 400, 8192,   100000,   50000,    2048,   8192,   2048),
    ('standard',   '标准版', '适合正式上线的小型业务与活跃迷你应用',         24000000,  30, TRUE, TRUE,
     200000,  3000000,  20480,  3072,  250000,  150000,  100, 400, 10240,  2000000,  1000000,  10240,  10240,  10240),
    ('pro',        '专业版', '适合成长型应用与中高并发实时联机服务',         82000000,  40, TRUE, TRUE,
     400000,  6000000,  40960,  5120,  500000,  300000,  100, 400, 51200,  7500000,  3000000,  51200,  51200,  51200),
    ('enterprise', '企业版', '适合高流量多应用团队与大规模商业化服务',       316000000, 50, TRUE, TRUE,
     1500000, 24000000, 163840, 10240, 1500000, 1000000, 100, 400, 102400, 15000000, 6000000,  153600, 102400, 153600),
    ('flagship',   '旗舰版', '适合超高并发峰值业务与重度存储/静态托管场景', 688000000, 60, TRUE, TRUE,
     4000000, 60000000, 512000, 10240, 5000000, 3000000, 100, 400, 512000, 37500000, 15000000, 512000, 512000, 512000)
ON CONFLICT DO NOTHING;
