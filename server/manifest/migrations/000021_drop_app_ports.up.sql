-- 000021_drop_app_ports.up.sql
-- 移除四层裸 TCP/UDP 公网端口池暴露功能，收敛为边缘网关 HTTP/HTTPS/WebSocket 单入口，避免端口暴露安全风险与端口冲突。

DROP TABLE IF EXISTS app_ports;
