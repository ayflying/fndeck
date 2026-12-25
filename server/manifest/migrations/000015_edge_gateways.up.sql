-- fndeck 000015 迁移：新增独立边缘网关（edge_gateways）纳管表，支撑 Hub 中枢总控与纯边缘零主库流量入口调度。

CREATE TABLE edge_gateways (
    id                BIGSERIAL    PRIMARY KEY,
    gateway_uid       VARCHAR(64)  NOT NULL,
    name              VARCHAR(64)  NOT NULL,
    region            VARCHAR(64)  NOT NULL DEFAULT '',
    public_url        VARCHAR(255) NOT NULL DEFAULT '',
    agent_ws_url      VARCHAR(255) NOT NULL DEFAULT '',
    peer_url          VARCHAR(255) NOT NULL DEFAULT '',
    token_hash        CHAR(64)     NOT NULL,
    weight            INT          NOT NULL DEFAULT 100,
    max_agents        INT          NOT NULL DEFAULT 0,
    status            VARCHAR(32)  NOT NULL DEFAULT 'offline',
    draining          BOOLEAN      NOT NULL DEFAULT FALSE,
    connected_agents  INT          NOT NULL DEFAULT 0,
    active_conns      INT          NOT NULL DEFAULT 0,
    blocked_ips_count INT          NOT NULL DEFAULT 0,
    version           VARCHAR(32)  NOT NULL DEFAULT '',
    arch              VARCHAR(32)  NOT NULL DEFAULT '',
    metrics_json      JSONB        NOT NULL DEFAULT '{}'::jsonb,
    last_heartbeat_at TIMESTAMPTZ  NULL,
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at        TIMESTAMPTZ  NULL
);

COMMENT ON TABLE  edge_gateways                   IS '独立边缘入口网关表（由 Hub 中枢统一纳管与自动调度分配给 Agent）';
COMMENT ON COLUMN edge_gateways.id                IS '边缘网关主键 ID';
COMMENT ON COLUMN edge_gateways.gateway_uid       IS '网关全局唯一标识（握手 X-Gateway-ID）';
COMMENT ON COLUMN edge_gateways.name              IS '网关备注名称';
COMMENT ON COLUMN edge_gateways.region            IS '区域或分组标签（留空表示全局通用）';
COMMENT ON COLUMN edge_gateways.public_url        IS '公网入口展示地址（供控制台运维查看与引导）';
COMMENT ON COLUMN edge_gateways.agent_ws_url      IS '供算力节点 Agent 主动建立数据隧道的 WebSocket 地址';
COMMENT ON COLUMN edge_gateways.peer_url          IS '可选跨网关兜底转发地址（HTTP/HTTPS）';
COMMENT ON COLUMN edge_gateways.token_hash        IS '网关持久认证令牌 SHA-256 哈希';
COMMENT ON COLUMN edge_gateways.weight            IS '调度权重（1~1000，越大优先级越高）';
COMMENT ON COLUMN edge_gateways.max_agents        IS '允许接入的最大 Agent 隧道数（0 表示不限）';
COMMENT ON COLUMN edge_gateways.status            IS '网关运行状态：online / offline / draining / disabled';
COMMENT ON COLUMN edge_gateways.draining          IS '是否处于排空维护模式（true 时 /health 返回 503 且摘除新隧道分配）';
COMMENT ON COLUMN edge_gateways.connected_agents  IS '当前已连入该网关的 Agent 隧道数';
COMMENT ON COLUMN edge_gateways.active_conns      IS '当前活跃公网连接数';
COMMENT ON COLUMN edge_gateways.blocked_ips_count IS '当前边缘生效的联防封禁 IP 数';
COMMENT ON COLUMN edge_gateways.version           IS '边缘网关程序版本号';
COMMENT ON COLUMN edge_gateways.arch              IS 'CPU 架构：amd64 / arm64';
COMMENT ON COLUMN edge_gateways.metrics_json      IS '最近心跳上报的流量、拦截、排队队列与主机指标概览（JSONB）';
COMMENT ON COLUMN edge_gateways.last_heartbeat_at IS '最近心跳上报时间';
COMMENT ON COLUMN edge_gateways.created_at        IS '创建时间';
COMMENT ON COLUMN edge_gateways.updated_at        IS '更新时间';
COMMENT ON COLUMN edge_gateways.deleted_at        IS '软删除时间';

CREATE UNIQUE INDEX uk_edge_gateways_uid_active   ON edge_gateways (gateway_uid) WHERE deleted_at IS NULL;
CREATE INDEX        idx_edge_gateways_status_reg  ON edge_gateways (status, region);
