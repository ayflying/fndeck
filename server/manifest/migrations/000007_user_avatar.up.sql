-- fndeck 主数据库迁移 000007：用户表新增头像地址字段（支持 Casdoor 等单点登录自动同步）

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS avatar_url VARCHAR(512) NOT NULL DEFAULT '';

COMMENT ON COLUMN users.avatar_url IS '用户头像地址（支持由 Casdoor 等外部单点登录自动同步）';
