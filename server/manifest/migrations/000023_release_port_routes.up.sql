-- fndeck 000023 迁移：为 app_releases 增加自定义镜像单容器多端口路径路由持久化字段（port_routes_json），
-- 支持纯 Docker 节点的镜像应用通过单一公网入口按路径前缀转发至容器内不同监听端口。

ALTER TABLE app_releases
    ADD COLUMN IF NOT EXISTS port_routes_json TEXT NOT NULL DEFAULT '';

COMMENT ON COLUMN app_releases.port_routes_json IS '自定义镜像多端口路径路由 JSON 数组（如 [{"path":"/api","port":8080}]），代码热加载模式为空';
