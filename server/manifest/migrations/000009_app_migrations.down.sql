-- fndeck 000009 回滚：删除应用跨节点池迁移任务表

DROP INDEX IF EXISTS uk_app_migrations_running;
DROP INDEX IF EXISTS idx_app_migrations_status;
DROP INDEX IF EXISTS idx_app_migrations_app_id;
DROP TABLE IF EXISTS app_migrations;
