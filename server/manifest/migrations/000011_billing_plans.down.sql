-- 回滚 fndeck 000011 迁移：移除个人套餐订阅表与包月套餐模板表

DROP TABLE IF EXISTS user_subscriptions;
DROP TABLE IF EXISTS billing_plans;
