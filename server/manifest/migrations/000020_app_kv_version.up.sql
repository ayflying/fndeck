-- 000020_app_kv_version.up.sql
-- 为 PostgreSQL 降级模式的 app_kv 表补充单调递增版本号，与 Redis KV 后端统一支持乐观锁 CAS 与原子安全解锁。

ALTER TABLE app_kv
    ADD COLUMN IF NOT EXISTS version BIGINT NOT NULL DEFAULT 1;

COMMENT ON COLUMN app_kv.version IS '记录版本号（每次写入/局部合并/原子增减自动递增，用于乐观锁 CAS 与安全解锁）';
