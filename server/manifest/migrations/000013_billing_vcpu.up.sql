-- fndeck 000013 迁移：云函数算力升级为 vCPU·秒 + 内存 GB·秒 双维度计费（对齐标准 Serverless 容器云模型）

-- 1. 小时用量与账单明细表新增 CPU 活跃算力（vCPUs）与常驻保活 CPU 算力（vCPUs）
ALTER TABLE billing_usage_hourly
    ADD COLUMN IF NOT EXISTS fn_vcpu_sec      DOUBLE PRECISION NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS fn_idle_vcpu_sec DOUBLE PRECISION NOT NULL DEFAULT 0;

COMMENT ON COLUMN billing_usage_hourly.fn_vcpu_sec      IS '本小时云函数活跃 CPU 使用量（vCPU·秒）';
COMMENT ON COLUMN billing_usage_hourly.fn_idle_vcpu_sec IS '本小时云函数常驻保活 CPU 使用量（vCPU·秒）';

-- 2. 包月套餐模板表新增云函数月度 CPU 算力配额（vCPU·秒/月）
ALTER TABLE billing_plans
    ADD COLUMN IF NOT EXISTS quota_monthly_vcpu_sec DOUBLE PRECISION NOT NULL DEFAULT 0;

COMMENT ON COLUMN billing_plans.quota_monthly_vcpu_sec IS '套餐包含云函数月度 CPU 使用量（vCPU·秒/月）';

-- 按默认单容器 0.5 核 / 256 MB（2 vCPUs : 1 GBs）的基准比例为存量套餐回填默认 CPU 算力配额
UPDATE billing_plans
SET quota_monthly_vcpu_sec = quota_monthly_gbs * 2
WHERE quota_monthly_vcpu_sec = 0 AND quota_monthly_gbs > 0;

-- 3. 资源上限防刷表同步新增每日/每月 CPU 算力上限（0 表示不限）
ALTER TABLE billing_daily_limits
    ADD COLUMN IF NOT EXISTS max_daily_vcpu_sec   DOUBLE PRECISION NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS max_monthly_vcpu_sec DOUBLE PRECISION NOT NULL DEFAULT 0;

COMMENT ON COLUMN billing_daily_limits.max_daily_vcpu_sec   IS '云函数每日最大 CPU 使用量（vCPU·秒，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_monthly_vcpu_sec IS '云函数每月最大 CPU 使用量（vCPU·秒/月，0 表示不限）';

-- 4. 同步补齐存量活跃应用订阅快照中的 quota_monthly_vcpu_sec 字段，避免升级后存量应用缺失 CPU 配额
UPDATE app_subscriptions s
SET quota_snapshot_json = jsonb_set(
    s.quota_snapshot_json,
    '{quota_monthly_vcpu_sec}',
    to_jsonb(
        COALESCE(
            NULLIF(p.quota_monthly_vcpu_sec, 0),
            COALESCE((s.quota_snapshot_json ->> 'quota_monthly_gbs')::DOUBLE PRECISION, 0) * 2
        )
    ),
    TRUE
)
FROM billing_plans p
WHERE p.id = s.plan_id
  AND s.status = 'active'
  AND NOT (s.quota_snapshot_json ? 'quota_monthly_vcpu_sec');
