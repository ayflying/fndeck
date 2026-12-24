-- fndeck 000014 迁移：保留现有 6 档（0~688 元/月），追加 4 档高阶商业大流量套餐（4999/9999/19999/29999 元/月）
-- 所有价格与 15 项配额均沿现有旗舰版（flagship）平滑递增，无同名冲突、无价格倒挂。

INSERT INTO billing_plans (
    code, name, description, price_month_micro, sort_order, is_public, is_enabled,
    quota_monthly_vcpu_sec, quota_monthly_gbs, quota_monthly_invocations, quota_monthly_fn_egress_mb,
    quota_db_storage_mb, quota_daily_ru, quota_daily_wu, quota_db_collections, quota_db_indexes,
    quota_cloud_storage_mb, quota_monthly_storage_download_ops, quota_monthly_storage_upload_ops, quota_monthly_storage_egress_mb,
    quota_static_storage_mb, quota_monthly_static_egress_mb
) VALUES
    ('enterprise_plus',     '企业增强版', '适合中大型商业集群、高并发实时联机与 TB 级存储流量业务',   4999000000,   70, TRUE, TRUE,
     30000000,  15000000, 200000000,  1024000,  51200,  15000000,  9000000,  300, 1200, 2048000, 100000000, 40000000,  4096000,  1024000, 4096000),
    ('team_advanced',       '团队进阶版', '适合多业务线并行、千万级日活与大规模数据读写场景',         9999000000,   80, TRUE, TRUE,
     40000000,  20000000, 400000000,  1536000,  102400, 30000000,  18000000, 300, 1200, 3072000, 200000000, 80000000,  5120000,  1536000, 5120000),
    ('team_flagship',       '团队旗舰版', '适合超大型商业平台、亿级月调用与高频多媒体分发业务',       19999000000,  90, TRUE, TRUE,
     80000000,  40000000, 800000000,  2560000,  204800, 60000000,  36000000, 300, 1200, 5120000, 400000000, 160000000, 8192000,  2560000, 8192000),
    ('enterprise_ultimate', '企业至尊版', '适合集团级峰值算力、十亿级调用与 10TB 级分发流量旗舰场景', 29999000000, 100, TRUE, TRUE,
     120000000, 60000000, 1000000000, 4096000,  307200, 100000000, 60000000, 300, 1200, 8192000, 600000000, 250000000, 10240000, 4096000, 10240000)
ON CONFLICT DO NOTHING;
