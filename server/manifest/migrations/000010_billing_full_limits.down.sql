-- 回滚 fndeck 000010 迁移：移除资源上限表扩展字段

ALTER TABLE billing_daily_limits
    DROP COLUMN IF EXISTS max_monthly_static_egress_mb,
    DROP COLUMN IF EXISTS max_static_storage_mb,
    DROP COLUMN IF EXISTS max_monthly_storage_egress_mb,
    DROP COLUMN IF EXISTS max_monthly_storage_upload_ops,
    DROP COLUMN IF EXISTS max_monthly_storage_download_ops,
    DROP COLUMN IF EXISTS max_cloud_storage_mb,
    DROP COLUMN IF EXISTS max_db_indexes,
    DROP COLUMN IF EXISTS max_db_collections,
    DROP COLUMN IF EXISTS max_db_storage_mb,
    DROP COLUMN IF EXISTS max_monthly_fn_egress_mb,
    DROP COLUMN IF EXISTS max_monthly_invocations,
    DROP COLUMN IF EXISTS max_monthly_gbs;
