-- 回滚 000024 迁移：恢复各档预置套餐原有前端静态托管容量默认值

UPDATE billing_plans
SET
    quota_static_storage_mb = CASE code
        WHEN 'free'                THEN 5120
        WHEN 'basic'               THEN 8192
        WHEN 'standard'            THEN 10240
        WHEN 'pro'                 THEN 51200
        WHEN 'enterprise'          THEN 102400
        WHEN 'flagship'            THEN 512000
        WHEN 'enterprise_plus'     THEN 1024000
        WHEN 'team_advanced'       THEN 1536000
        WHEN 'team_flagship'       THEN 2560000
        WHEN 'enterprise_ultimate' THEN 4096000
        ELSE quota_static_storage_mb
    END,
    updated_at = NOW()
WHERE deleted_at IS NULL
  AND code IN (
      'free', 'basic', 'standard', 'pro', 'enterprise', 'flagship',
      'enterprise_plus', 'team_advanced', 'team_flagship', 'enterprise_ultimate'
  );

UPDATE app_subscriptions s
SET
    quota_snapshot_json = jsonb_set(
        s.quota_snapshot_json,
        '{quota_static_storage_mb}',
        to_jsonb(p.quota_static_storage_mb),
        TRUE
    ),
    updated_at = NOW()
FROM billing_plans p
WHERE s.status = 'active'
  AND p.deleted_at IS NULL
  AND s.plan_code = p.code
  AND p.code IN (
      'free', 'basic', 'standard', 'pro', 'enterprise', 'flagship',
      'enterprise_plus', 'team_advanced', 'team_flagship', 'enterprise_ultimate'
  );

COMMENT ON COLUMN billing_plans.quota_db_storage_mb     IS '套餐包含云数据库容量（MB）';
COMMENT ON COLUMN billing_plans.quota_static_storage_mb IS '套餐包含前端网页托管容量（MB）';
