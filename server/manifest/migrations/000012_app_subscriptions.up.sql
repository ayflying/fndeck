-- fndeck 000012 迁移：将包月套餐订阅从账号级重构为应用级（app_subscriptions），
-- 存量未选套餐应用默认归属免费版（free，默认关闭超额转按量），并移除旧账号级订阅表（user_subscriptions）。

CREATE TABLE IF NOT EXISTS app_subscriptions (
    id                  BIGSERIAL    PRIMARY KEY,
    app_id              BIGINT       NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    user_id             BIGINT       NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    plan_id             BIGINT       NOT NULL REFERENCES billing_plans(id),
    plan_code           VARCHAR(32)  NOT NULL,
    plan_name           VARCHAR(64)  NOT NULL,
    status              VARCHAR(24)  NOT NULL DEFAULT 'active',
    period_start        TIMESTAMPTZ  NOT NULL,
    period_end          TIMESTAMPTZ  NOT NULL,
    overage_payg        BOOLEAN      NOT NULL DEFAULT FALSE,
    auto_renew          BOOLEAN      NOT NULL DEFAULT FALSE,
    paid_micro          BIGINT       NOT NULL DEFAULT 0,
    quota_snapshot_json JSONB        NOT NULL DEFAULT '{}'::jsonb,
    created_at          TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uk_app_subscriptions_active
    ON app_subscriptions (app_id) WHERE status = 'active';
CREATE INDEX IF NOT EXISTS idx_app_subscriptions_user_status
    ON app_subscriptions (user_id, status, period_end DESC);
CREATE INDEX IF NOT EXISTS idx_app_subscriptions_app_status
    ON app_subscriptions (app_id, status, period_end DESC);

COMMENT ON TABLE  app_subscriptions                     IS '应用级包月套餐订阅记录表（每个应用同一时刻必有且仅有 1 个生效套餐）';
COMMENT ON COLUMN app_subscriptions.id                  IS '订阅记录主键 ID';
COMMENT ON COLUMN app_subscriptions.app_id              IS '所属迷你应用 ID';
COMMENT ON COLUMN app_subscriptions.user_id             IS '结算所属个人用户 ID（工作空间所有者）';
COMMENT ON COLUMN app_subscriptions.plan_id             IS '关联套餐模板 ID';
COMMENT ON COLUMN app_subscriptions.plan_code           IS '订阅时刻套餐编码快照';
COMMENT ON COLUMN app_subscriptions.plan_name           IS '订阅时刻套餐名称快照';
COMMENT ON COLUMN app_subscriptions.status              IS '订阅状态：active（生效中）/ expired（已到期）/ cancelled（已降级、退订或升配替代）';
COMMENT ON COLUMN app_subscriptions.period_start        IS '当前套餐周期开始时间';
COMMENT ON COLUMN app_subscriptions.period_end          IS '当前套餐周期结束时间';
COMMENT ON COLUMN app_subscriptions.overage_payg        IS '超出套餐额度后是否自动转按量计费（false 时超额返回 429 拦截）';
COMMENT ON COLUMN app_subscriptions.auto_renew          IS '到期后是否自动续订（免费套餐默认自动顺延周期）';
COMMENT ON COLUMN app_subscriptions.paid_micro          IS '本次订阅实付金额（微元）';
COMMENT ON COLUMN app_subscriptions.quota_snapshot_json IS '订阅时刻锁定的十四项配额 JSON 快照';
COMMENT ON COLUMN app_subscriptions.created_at          IS '创建时间';
COMMENT ON COLUMN app_subscriptions.updated_at          IS '更新时间';

COMMENT ON TABLE billing_plans IS '包月套餐模板表（应用级订阅，支持后台动态配置价格与十四项配额）';

-- 确保默认免费版套餐模板存在
INSERT INTO billing_plans (
    code, name, description, price_month_micro, sort_order, is_public, is_enabled,
    quota_monthly_gbs, quota_monthly_invocations, quota_monthly_fn_egress_mb,
    quota_db_storage_mb, quota_daily_ru, quota_daily_wu, quota_db_collections, quota_db_indexes,
    quota_cloud_storage_mb, quota_monthly_storage_download_ops, quota_monthly_storage_upload_ops, quota_monthly_storage_egress_mb,
    quota_static_storage_mb, quota_monthly_static_egress_mb
) VALUES (
    'free', '免费版', '适合个人学习、轻量原型与低频工具体验', 0, 10, TRUE, TRUE,
    1000, 15000, 1024, 2048, 500, 300, 100, 400, 5120, 2000, 1000, 1024, 5120, 1024
) ON CONFLICT DO NOTHING;

-- 为所有存量未删除且尚未分配套餐的应用，默认初始化「免费版」生效订阅（关闭超额转按量，自动顺延周期）
INSERT INTO app_subscriptions (
    app_id, user_id, plan_id, plan_code, plan_name, status,
    period_start, period_end, overage_payg, auto_renew, paid_micro, quota_snapshot_json
)
SELECT
    a.id,
    w.owner_user_id,
    p.id,
    p.code,
    p.name,
    'active',
    NOW(),
    NOW() + INTERVAL '30 days',
    FALSE,
    TRUE,
    0,
    jsonb_build_object(
        'quota_monthly_gbs', p.quota_monthly_gbs,
        'quota_monthly_invocations', p.quota_monthly_invocations,
        'quota_monthly_fn_egress_mb', p.quota_monthly_fn_egress_mb,
        'quota_db_storage_mb', p.quota_db_storage_mb,
        'quota_daily_ru', p.quota_daily_ru,
        'quota_daily_wu', p.quota_daily_wu,
        'quota_db_collections', p.quota_db_collections,
        'quota_db_indexes', p.quota_db_indexes,
        'quota_cloud_storage_mb', p.quota_cloud_storage_mb,
        'quota_monthly_storage_download_ops', p.quota_monthly_storage_download_ops,
        'quota_monthly_storage_upload_ops', p.quota_monthly_storage_upload_ops,
        'quota_monthly_storage_egress_mb', p.quota_monthly_storage_egress_mb,
        'quota_static_storage_mb', p.quota_static_storage_mb,
        'quota_monthly_static_egress_mb', p.quota_monthly_static_egress_mb
    )
FROM apps a
JOIN workspaces w ON w.id = a.workspace_id
JOIN billing_plans p ON p.code = 'free' AND p.deleted_at IS NULL
WHERE a.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM app_subscriptions s
      WHERE s.app_id = a.id AND s.status = 'active'
  );

-- 移除已废弃的账号级套餐订阅表
DROP TABLE IF EXISTS user_subscriptions;
