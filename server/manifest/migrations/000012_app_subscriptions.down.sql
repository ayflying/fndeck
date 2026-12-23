-- 回滚 000012 迁移：移除应用级套餐订阅表并恢复账号级订阅表

DROP TABLE IF EXISTS app_subscriptions;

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
COMMENT ON TABLE  billing_plans                          IS '包月套餐模板表（账号级订阅，支持后台动态配置价格与十四项配额）';
