-- fndeck 000008 迁移：为小时用量明细表补齐云存储与前端静态托管独立计量维度（供应用详情资源概况独立展示）

ALTER TABLE billing_usage_hourly
    ADD COLUMN IF NOT EXISTS storage_bytes        BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS storage_upload_ops   BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS storage_download_ops BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS storage_egress_bytes BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS static_bytes         BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS static_requests      BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS static_egress_bytes  BIGINT NOT NULL DEFAULT 0;

COMMENT ON COLUMN billing_usage_hourly.storage_bytes        IS '本小时采样的应用云存储占用容量（字节）';
COMMENT ON COLUMN billing_usage_hourly.storage_upload_ops   IS '本小时应用云存储上传请求次数';
COMMENT ON COLUMN billing_usage_hourly.storage_download_ops IS '本小时应用云存储下载请求次数';
COMMENT ON COLUMN billing_usage_hourly.storage_egress_bytes IS '本小时应用云存储下载出网流量（字节）';
COMMENT ON COLUMN billing_usage_hourly.static_bytes         IS '本小时采样的前端静态托管生效容量（字节）';
COMMENT ON COLUMN billing_usage_hourly.static_requests      IS '本小时前端静态托管访问次数';
COMMENT ON COLUMN billing_usage_hourly.static_egress_bytes  IS '本小时前端静态托管出网流量（字节）';
