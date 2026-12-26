-- fndeck 000016 迁移：支持纯 Docker 跨机多实例自动弹缩、应用级粘性路由策略与四层 TCP/UDP(KCP) 端口暴露。

ALTER TABLE apps
    ADD COLUMN IF NOT EXISTS routing_strategy VARCHAR(32)  NOT NULL DEFAULT 'least_conn',
    ADD COLUMN IF NOT EXISTS sticky_key       VARCHAR(128) NOT NULL DEFAULT '';

COMMENT ON COLUMN apps.routing_strategy IS '应用多实例路由策略：least_conn（最少连接）/ round_robin（轮询）/ consistent_hash（粘性一致性哈希）';
COMMENT ON COLUMN apps.sticky_key       IS '粘性路由键提取规则（如 query:room_id、header:X-Room-ID、client_ip）';

CREATE TABLE app_deployments (
    id               BIGSERIAL   PRIMARY KEY,
    app_id           BIGINT      NOT NULL,
    node_id          BIGINT      NOT NULL,
    desired_replicas INT         NOT NULL DEFAULT 1,
    max_replicas     INT         NOT NULL DEFAULT 1,
    ready_replicas   INT         NOT NULL DEFAULT 0,
    active_conns     INT         NOT NULL DEFAULT 0,
    weight           INT         NOT NULL DEFAULT 100,
    status           VARCHAR(32) NOT NULL DEFAULT 'pending',
    draining         BOOLEAN     NOT NULL DEFAULT FALSE,
    endpoints_json   JSONB       NOT NULL DEFAULT '[]'::jsonb,
    last_sync_at     TIMESTAMPTZ NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at       TIMESTAMPTZ NULL
);

COMMENT ON TABLE  app_deployments                  IS '应用跨节点多实例部署表（支持纯 Docker 与 K3s 应用同时分布到多台算力节点并独立弹缩）';
COMMENT ON COLUMN app_deployments.id               IS '部署记录主键 ID';
COMMENT ON COLUMN app_deployments.app_id           IS '所属应用 ID';
COMMENT ON COLUMN app_deployments.node_id          IS '承接该应用副本的算力节点 ID';
COMMENT ON COLUMN app_deployments.desired_replicas IS '本节点期望最低副本数';
COMMENT ON COLUMN app_deployments.max_replicas     IS '本节点允许自动扩容的最大副本数';
COMMENT ON COLUMN app_deployments.ready_replicas   IS '本节点当前运行就绪副本数（由心跳回写）';
COMMENT ON COLUMN app_deployments.active_conns     IS '本节点该应用当前在途活跃连接数（由心跳回写）';
COMMENT ON COLUMN app_deployments.weight           IS '该节点后端路由权重（1~1000）';
COMMENT ON COLUMN app_deployments.status           IS '节点部署状态：pending / running / sleeping / draining / error';
COMMENT ON COLUMN app_deployments.draining         IS '是否处于排空下线中（true 时不再分配新请求与新长连接）';
COMMENT ON COLUMN app_deployments.endpoints_json   IS '本节点各容器副本实时状态与本地端口映射清单（JSONB）';
COMMENT ON COLUMN app_deployments.last_sync_at     IS '最近一次下发或心跳同步时间';
COMMENT ON COLUMN app_deployments.created_at       IS '创建时间';
COMMENT ON COLUMN app_deployments.updated_at       IS '更新时间';
COMMENT ON COLUMN app_deployments.deleted_at       IS '软删除时间';

CREATE UNIQUE INDEX uk_app_deployments_app_node_active ON app_deployments (app_id, node_id) WHERE deleted_at IS NULL;
CREATE INDEX        idx_app_deployments_node_status    ON app_deployments (node_id, status) WHERE deleted_at IS NULL;

-- 为既有应用平滑回填主节点部署记录，保持 100% 向后兼容
INSERT INTO app_deployments (app_id, node_id, desired_replicas, max_replicas, status, last_sync_at)
SELECT id, assigned_node_id, 1, 1, COALESCE(NULLIF(status, ''), 'created'), NOW()
FROM apps
WHERE assigned_node_id IS NOT NULL
  AND assigned_node_id > 0
  AND deleted_at IS NULL
ON CONFLICT DO NOTHING;

CREATE TABLE app_ports (
    id             BIGSERIAL    PRIMARY KEY,
    app_id         BIGINT       NOT NULL,
    protocol       VARCHAR(16)  NOT NULL,
    container_port INT          NOT NULL,
    public_port    INT          NOT NULL,
    enabled        BOOLEAN      NOT NULL DEFAULT TRUE,
    note           VARCHAR(128) NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at     TIMESTAMPTZ  NULL
);

COMMENT ON TABLE  app_ports                IS '应用四层裸 TCP / UDP(KCP) 公网端口暴露映射表';
COMMENT ON COLUMN app_ports.id             IS '端口映射主键 ID';
COMMENT ON COLUMN app_ports.app_id         IS '所属应用 ID';
COMMENT ON COLUMN app_ports.protocol       IS '传输层协议：tcp 或 udp（KCP/游戏服选 udp）';
COMMENT ON COLUMN app_ports.container_port IS '容器内部业务监听端口（1~65535）';
COMMENT ON COLUMN app_ports.public_port    IS '边缘网关公网端口池自动分配或指定的对外端口';
COMMENT ON COLUMN app_ports.enabled        IS '是否启用对外转发';
COMMENT ON COLUMN app_ports.note           IS '端口用途备注（如 KCP战斗服、TCP游戏网关）';
COMMENT ON COLUMN app_ports.created_at     IS '创建时间';
COMMENT ON COLUMN app_ports.updated_at     IS '更新时间';
COMMENT ON COLUMN app_ports.deleted_at     IS '软删除时间';

CREATE UNIQUE INDEX uk_app_ports_proto_public_active    ON app_ports (protocol, public_port) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX uk_app_ports_app_proto_cport_active ON app_ports (app_id, protocol, container_port) WHERE deleted_at IS NULL;
CREATE INDEX        idx_app_ports_app_enabled           ON app_ports (app_id, enabled) WHERE deleted_at IS NULL;
