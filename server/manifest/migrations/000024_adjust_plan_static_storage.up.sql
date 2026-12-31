-- fndeck 000024 迁移：收紧各档预置套餐的前端静态托管容量（与内置云存储拉开清晰定位差异，约为云存储的 4%~10%），
-- 同步更新存量生效订阅中的前端托管容量快照，并明确数据库容量配额涵盖 PostgreSQL 与 KV 缓存合计。

UPDATE billing_plans
SET
    quota_static_storage_mb = CASE code
        WHEN 'free'                THEN 200
        WHEN 'basic'               THEN 512
        WHEN 'standard'            THEN 1024
        WHEN 'pro'                 THEN 5120
        WHEN 'enterprise'          THEN 10240
        WHEN 'flagship'            THEN 51200
        WHEN 'enterprise_plus'     THEN 102400
        WHEN 'team_advanced'       THEN 153600
        WHEN 'team_flagship'       THEN 256000
        WHEN 'enterprise_ultimate' THEN 512000
        ELSE quota_static_storage_mb
    END,
    updated_at = NOW()
WHERE deleted_at IS NULL
  AND code IN (
      'free', 'basic', 'standard', 'pro', 'enterprise', 'flagship',
      'enterprise_plus', 'team_advanced', 'team_flagship', 'enterprise_ultimate'
  );

-- 同步刷新已生效应用订阅的静态托管容量快照，避免存量应用继续持有旧版 1:1 过高静态托管额度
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

COMMENT ON COLUMN billing_plans.quota_db_storage_mb     IS '套餐包含云数据库容量（MB，含 PostgreSQL 独立 Schema、Collections 与 KV 缓存合计）';
COMMENT ON COLUMN billing_plans.quota_static_storage_mb IS '套餐包含前端网页托管容量（MB，专用于前端构建产物静态发布，显著小于云存储容量）';
