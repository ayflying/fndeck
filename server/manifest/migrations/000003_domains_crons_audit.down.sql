-- fndeck 000003 迁移回滚：删除审计日志表、定时任务表与自定义域名表

DROP TABLE IF EXISTS audit_logs;
DROP TABLE IF EXISTS app_crons;
DROP TABLE IF EXISTS app_domains;
