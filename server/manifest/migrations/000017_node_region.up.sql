-- fndeck 000017 迁移：为算力节点增加所属地域/机房分组字段（region），支持边缘网关与算力节点同区亲和调度。

ALTER TABLE nodes
    ADD COLUMN IF NOT EXISTS region VARCHAR(64) NOT NULL DEFAULT '';

COMMENT ON COLUMN nodes.region IS '算力节点所属地域/机房分组标识（如 cn-east / hk / us-west，用于边缘网关与同区算力节点亲和调度）';

CREATE INDEX IF NOT EXISTS idx_nodes_region ON nodes (region) WHERE deleted_at IS NULL;
