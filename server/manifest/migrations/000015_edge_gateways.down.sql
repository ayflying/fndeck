-- fndeck 000015 回滚：移除独立边缘网关（edge_gateways）表。

DROP INDEX IF EXISTS idx_edge_gateways_status_reg;
DROP INDEX IF EXISTS uk_edge_gateways_uid_active;
DROP TABLE IF EXISTS edge_gateways;
