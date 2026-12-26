-- fndeck 000019 迁移：新增应用级协作者表（app_members），支持按单个应用授予 developer / viewer 协作权限，
-- 无需将外部协作者加入整个工作空间即可协同开发、发版与查看日志。

CREATE TABLE IF NOT EXISTS app_members (
    id          BIGSERIAL    PRIMARY KEY,
    app_id      BIGINT       NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    user_id     BIGINT       NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role        VARCHAR(32)  NOT NULL DEFAULT 'developer',
    created_by  BIGINT       NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at  TIMESTAMPTZ
);

COMMENT ON TABLE app_members IS '应用级协作者表：为单个应用授予独立于工作空间成员的 developer / viewer 协作权限';
COMMENT ON COLUMN app_members.id IS '主键 ID';
COMMENT ON COLUMN app_members.app_id IS '关联应用 ID（apps.id）';
COMMENT ON COLUMN app_members.user_id IS '协作者用户 ID（users.id）';
COMMENT ON COLUMN app_members.role IS '应用协作角色：developer（开发与发版）/ viewer（只读查看）';
COMMENT ON COLUMN app_members.created_by IS '添加该协作者的操作人用户 ID';
COMMENT ON COLUMN app_members.created_at IS '创建时间';
COMMENT ON COLUMN app_members.updated_at IS '更新时间';
COMMENT ON COLUMN app_members.deleted_at IS '软删除时间';

CREATE UNIQUE INDEX IF NOT EXISTS uk_app_members_app_user ON app_members (app_id, user_id) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_app_members_user_id ON app_members (user_id) WHERE deleted_at IS NULL;
