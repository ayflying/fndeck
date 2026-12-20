-- fndeck 000004 迁移回滚：删除个人账号按量计费域全部 4 张表

DROP TABLE IF EXISTS billing_ledger;
DROP TABLE IF EXISTS billing_usage_hourly;
DROP TABLE IF EXISTS billing_daily_limits;
DROP TABLE IF EXISTS user_billing_accounts;
