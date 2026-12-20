-- fndeck 000005 迁移回滚：删除告警历史、告警渠道、静态托管版本与云存储文件表

DROP TABLE IF EXISTS alert_events;
DROP TABLE IF EXISTS alert_channels;
DROP TABLE IF EXISTS app_static_sites;
DROP TABLE IF EXISTS app_files;
