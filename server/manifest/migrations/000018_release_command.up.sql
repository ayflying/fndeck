-- fndeck 000018 迁移：为 app_releases 增加自定义容器镜像启动命令持久化字段（command_json），
-- 确保自定义镜像应用在 Agent 重启、故障转移、回滚及跨节点池迁移时完整保留启动参数。

ALTER TABLE app_releases
    ADD COLUMN IF NOT EXISTS command_json TEXT NOT NULL DEFAULT '';

COMMENT ON COLUMN app_releases.command_json IS '自定义容器镜像覆盖启动命令 JSON 数组（如 ["node","server.js"]），代码热加载模式为空';
