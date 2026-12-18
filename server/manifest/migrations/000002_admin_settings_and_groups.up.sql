-- fndeck 000002 迁移：新增系统动态配置表（OTLP/S3/平台策略）、用户组表与用户组成员关联表

-- =====================================================================
-- 1. system_settings（系统级动态配置表，敏感配置加密落盘）
-- =====================================================================
CREATE TABLE system_settings (
    id           BIGSERIAL   PRIMARY KEY,
    setting_key  VARCHAR(64) NOT NULL UNIQUE,
    value_cipher TEXT        NOT NULL DEFAULT '',
    updated_by   BIGINT      NULL REFERENCES users(id),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE  system_settings              IS '系统级动态配置表（承载 OTLP、S3 对象存储与平台基础策略，敏感配置密文落盘）';
COMMENT ON COLUMN system_settings.id           IS '配置主键 ID';
COMMENT ON COLUMN system_settings.setting_key  IS '配置键名（如 otlp、s3、general）';
COMMENT ON COLUMN system_settings.value_cipher IS '配置 JSON 密文（AES-256-GCM 加密编码）';
COMMENT ON COLUMN system_settings.updated_by   IS '最后修改人用户 ID';
COMMENT ON COLUMN system_settings.created_at   IS '创建时间';
COMMENT ON COLUMN system_settings.updated_at   IS '更新时间';

-- =====================================================================
-- 2. user_groups（平台用户组表）
-- =====================================================================
CREATE TABLE user_groups (
    id               BIGSERIAL    PRIMARY KEY,
    slug             VARCHAR(64)  NOT NULL,
    name             VARCHAR(64)  NOT NULL,
    description      VARCHAR(255) NOT NULL DEFAULT '',
    quota_json       JSONB        NOT NULL DEFAULT '{}'::jsonb,
    allowed_pool_ids JSONB        NOT NULL DEFAULT '[]'::jsonb,
    created_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at       TIMESTAMPTZ  NULL
);

CREATE UNIQUE INDEX uk_user_groups_slug_active ON user_groups (slug) WHERE deleted_at IS NULL;

COMMENT ON TABLE  user_groups                  IS '平台用户组表（用于批量分配资源配额模板与可调度节点池授权）';
COMMENT ON COLUMN user_groups.id               IS '用户组主键 ID';
COMMENT ON COLUMN user_groups.slug             IS '用户组唯一短名（小写字母数字连字符）';
COMMENT ON COLUMN user_groups.name             IS '用户组显示名称';
COMMENT ON COLUMN user_groups.description      IS '用户组用途说明';
COMMENT ON COLUMN user_groups.quota_json       IS '组配额模板 JSON（最大应用数、副本上限、CPU/内存、是否允许镜像与 PG）';
COMMENT ON COLUMN user_groups.allowed_pool_ids IS '授权该用户组可调度的节点池 ID 数组';
COMMENT ON COLUMN user_groups.created_at       IS '创建时间';
COMMENT ON COLUMN user_groups.updated_at       IS '更新时间';
COMMENT ON COLUMN user_groups.deleted_at       IS '软删除时间';

-- =====================================================================
-- 3. user_group_members（用户组成员关联表）
-- =====================================================================
CREATE TABLE user_group_members (
    id         BIGSERIAL   PRIMARY KEY,
    group_id   BIGINT      NOT NULL REFERENCES user_groups(id) ON DELETE CASCADE,
    user_id    BIGINT      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX uk_user_group_members_pair ON user_group_members (group_id, user_id);
CREATE INDEX idx_user_group_members_user       ON user_group_members (user_id);

COMMENT ON TABLE  user_group_members            IS '用户组成员关联表';
COMMENT ON COLUMN user_group_members.id         IS '关联记录主键 ID';
COMMENT ON COLUMN user_group_members.group_id   IS '所属用户组 ID';
COMMENT ON COLUMN user_group_members.user_id    IS '成员用户 ID';
COMMENT ON COLUMN user_group_members.created_at IS '加入时间';
COMMENT ON COLUMN user_group_members.updated_at IS '更新时间';
