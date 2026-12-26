-- fndeck 000017 回滚：移除算力节点所属地域/机房分组字段。

DROP INDEX IF EXISTS idx_nodes_region;

ALTER TABLE nodes
    DROP COLUMN IF EXISTS region;
