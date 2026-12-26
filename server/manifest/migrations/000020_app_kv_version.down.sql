-- 000020_app_kv_version.down.sql

ALTER TABLE app_kv
    DROP COLUMN IF EXISTS version;
