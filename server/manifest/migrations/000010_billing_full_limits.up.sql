-- fndeck 000010 迁移：为资源上限防刷表补齐四大类十四项细粒度限额（云函数按月、云数据库容量/集合/索引、云存储容量/上传/下载/出网、前端网页托管容量/出网）

ALTER TABLE billing_daily_limits
    ADD COLUMN IF NOT EXISTS max_monthly_gbs                   DOUBLE PRECISION NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS max_monthly_invocations           BIGINT           NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS max_monthly_fn_egress_mb          BIGINT           NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS max_db_storage_mb                 BIGINT           NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS max_db_collections                INTEGER          NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS max_db_indexes                    INTEGER          NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS max_cloud_storage_mb              BIGINT           NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS max_monthly_storage_download_ops  BIGINT           NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS max_monthly_storage_upload_ops    BIGINT           NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS max_monthly_storage_egress_mb     BIGINT           NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS max_static_storage_mb             BIGINT           NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS max_monthly_static_egress_mb      BIGINT           NOT NULL DEFAULT 0;

COMMENT ON COLUMN billing_daily_limits.max_monthly_gbs                  IS '云函数每月最大资源使用量（GBs/月，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_monthly_invocations          IS '云函数每月最大调用次数（次/月，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_monthly_fn_egress_mb         IS '云函数每月最大出网流量（MB/月，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_db_storage_mb                IS '云数据库最大容量（MB，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_db_collections               IS '云数据库最大集合或数据表数量（个，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_db_indexes                   IS '云数据库最大索引数量（个，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_cloud_storage_mb             IS '内置云存储最大容量（MB，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_monthly_storage_download_ops IS '内置云存储每月最大下载操作次数（次/月，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_monthly_storage_upload_ops   IS '内置云存储每月最大上传操作次数（次/月，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_monthly_storage_egress_mb    IS '内置云存储每月最大出网流量（MB/月，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_static_storage_mb            IS '前端网页托管最大容量（MB，0 表示不限）';
COMMENT ON COLUMN billing_daily_limits.max_monthly_static_egress_mb     IS '前端网页托管每月最大出网流量（MB/月，0 表示不限）';
