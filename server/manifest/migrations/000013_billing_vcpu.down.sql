-- fndeck 000013 回滚：移除云函数 vCPU·秒 双维度计费新增字段

ALTER TABLE billing_daily_limits
    DROP COLUMN IF EXISTS max_monthly_vcpu_sec,
    DROP COLUMN IF EXISTS max_daily_vcpu_sec;

ALTER TABLE billing_plans
    DROP COLUMN IF EXISTS quota_monthly_vcpu_sec;

ALTER TABLE billing_usage_hourly
    DROP COLUMN IF EXISTS fn_idle_vcpu_sec,
    DROP COLUMN IF EXISTS fn_vcpu_sec;
