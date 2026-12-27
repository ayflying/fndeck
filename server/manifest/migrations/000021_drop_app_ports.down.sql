-- 000021_drop_app_ports.down.sql
-- 回滚恢复 app_ports 表结构。

CREATE TABLE IF NOT EXISTS app_ports (
    id             BIGSERIAL   PRIMARY KEY,
    app_id         BIGINT      NOT NULL REFERENCES apps(id),
    protocol       VARCHAR(8)  NOT NULL,
    container_port INT         NOT NULL,
    public_port    INT         NOT NULL,
    enabled        BOOLEAN     NOT NULL DEFAULT TRUE,
    note           VARCHAR(128) NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at     TIMESTAMPTZ NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_app_ports_public
    ON app_ports (protocol, public_port)
    WHERE deleted_at IS NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uq_app_ports_app_container
    ON app_ports (app_id, protocol, container_port)
    WHERE deleted_at IS NULL;

COMMENT ON TABLE app_ports IS '应用四层裸 TCP/UDP 公网端口映射表（已于 000021 迁移下线）';
