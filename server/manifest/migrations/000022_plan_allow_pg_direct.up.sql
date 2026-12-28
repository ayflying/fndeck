-- 为包月套餐模板新增 PostgreSQL 直连开关（免费版默认关闭，付费套餐默认开启）
ALTER TABLE billing_plans
    ADD COLUMN IF NOT EXISTS allow_pg_direct BOOLEAN NOT NULL DEFAULT FALSE;

COMMENT ON COLUMN billing_plans.allow_pg_direct IS '是否允许容器通过 DATABASE_URL 直连独立 PostgreSQL Schema（免费版默认关闭，付费套餐默认开启）';

UPDATE billing_plans
SET allow_pg_direct = TRUE
WHERE price_month_micro > 0;
