-- 000006_data_pools.down.sql
-- 回滚数据资源池与数据节点表结构变更。

ALTER TABLE apps
    DROP COLUMN IF EXISTS redis_node_id,
    DROP COLUMN IF EXISTS pg_node_id;

ALTER TABLE node_pools
    DROP COLUMN IF EXISTS default_redis_pool_id,
    DROP COLUMN IF EXISTS default_pg_pool_id;

DROP TABLE IF EXISTS data_nodes;
DROP TABLE IF EXISTS data_pools;
