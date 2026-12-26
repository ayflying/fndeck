-- fndeck 000016 回滚：移除四层端口表、多实例部署表及 apps 路由策略列。

DROP TABLE IF EXISTS app_ports;
DROP TABLE IF EXISTS app_deployments;

ALTER TABLE apps
    DROP COLUMN IF EXISTS sticky_key,
    DROP COLUMN IF EXISTS routing_strategy;
