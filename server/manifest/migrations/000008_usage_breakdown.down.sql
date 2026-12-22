-- fndeck 000008 回滚：移除云存储与前端静态托管独立计量字段

ALTER TABLE billing_usage_hourly
    DROP COLUMN IF EXISTS static_egress_bytes,
    DROP COLUMN IF EXISTS static_requests,
    DROP COLUMN IF EXISTS static_bytes,
    DROP COLUMN IF EXISTS storage_egress_bytes,
    DROP COLUMN IF EXISTS storage_download_ops,
    DROP COLUMN IF EXISTS storage_upload_ops,
    DROP COLUMN IF EXISTS storage_bytes;
