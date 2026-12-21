-- 回滚迁移 000007：移除用户表头像地址字段

ALTER TABLE users
    DROP COLUMN IF EXISTS avatar_url;
