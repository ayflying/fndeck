-- 回滚 fndeck 主数据库初始化迁移脚本（按外键依赖逆序删除）

DROP TABLE IF EXISTS app_collection_items;
DROP TABLE IF EXISTS app_kv;
DROP TABLE IF EXISTS app_envs;
DROP TABLE IF EXISTS app_releases;
DROP TABLE IF EXISTS apps;
DROP TABLE IF EXISTS nodes;
DROP TABLE IF EXISTS node_pools;
DROP TABLE IF EXISTS api_tokens;
DROP TABLE IF EXISTS workspace_members;
DROP TABLE IF EXISTS workspaces;
DROP TABLE IF EXISTS users;
