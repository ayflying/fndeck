package edgegateway

import (
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/ayflying/fndeck/server/internal/hostmetrics"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// AdvertisedEndpoints 封装边缘网关在容器编排中配置的外网/隧道地址与本地监听地址。
// 网关在握手请求头与周期心跳中自动上报给 Hub，由 Hub 统一计算生效隧道地址并下发给全网 Agent，
// 从而省去在控制台手工重复填写 Agent WS URL。
type AdvertisedEndpoints struct {
	PublicURL   string // 容器编排配置的公网入口（FNDECK_PUBLIC_URL），例如 https://gw1.example.com 或 http://1.2.3.4:18080
	AgentWSURL  string // 可选：容器编排显式指定的 Agent 数据隧道地址（FNDECK_AGENT_WS_URL）
	QuicAddr    string // 可选：QUIC Datagram UDP 隧道监听地址（如 :18443 或 外网IP:18443）
	PeerURL     string // 可选：容器编排显式指定的跨网关兜底转发地址（FNDECK_PEER_URL）
	L4PortRange string // 可选：开启的四层端口池范围（如 30000-39999）
	ListenAddr  string // 网关监听地址（FNDECK_LISTEN_ADDR），用于解析端口供本机自动发现
}

// ParseListenPort 从监听地址（如 ":18080"、"0.0.0.0:8000"）提取有效 TCP 端口号。
func ParseListenPort(listenAddr string) int {
	raw := strings.TrimSpace(listenAddr)
	if raw == "" {
		return 0
	}
	_, portStr, err := net.SplitHostPort(raw)
	if err != nil {
		return 0
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return 0
	}
	return port
}

// ApplyHandshakeHeaders 将编排上报地址与宿主机网卡自动探测 IP 写入 WebSocket 握手头，
// 确保网关刚上线瞬间 Hub 就能立刻为在线 Agent 分配正确的数据隧道。
func (a AdvertisedEndpoints) ApplyHandshakeHeaders(header http.Header, hostIPs []string) {
	if header == nil {
		return
	}
	if pub := strings.TrimRight(strings.TrimSpace(a.PublicURL), "/"); pub != "" {
		header.Set(tunnel.HeaderGwPublicURL, pub)
	}
	if ws := strings.TrimSpace(a.AgentWSURL); ws != "" {
		header.Set(tunnel.HeaderGwAgentWSURL, ws)
	}
	if q := strings.TrimSpace(a.QuicAddr); q != "" {
		header.Set(tunnel.HeaderGwQuicAddr, q)
	}
	if peer := strings.TrimRight(strings.TrimSpace(a.PeerURL), "/"); peer != "" {
		header.Set(tunnel.HeaderGwPeerURL, peer)
	}
	if port := ParseListenPort(a.ListenAddr); port > 0 {
		header.Set(tunnel.HeaderGwListenPort, strconv.Itoa(port))
	}
	if len(hostIPs) > 0 {
		header.Set(tunnel.HeaderGwHostIPs, strings.Join(hostIPs, ","))
	}
}

// FillHeartbeat 将当前编排地址、监听端口与宿主机自动探测 IP 注入网关心跳载荷。
func (a AdvertisedEndpoints) FillHeartbeat(hb *tunnel.GatewayHeartbeatPayload, hostIPs []string) {
	if hb == nil {
		return
	}
	hb.AdvertisedPublicURL = strings.TrimRight(strings.TrimSpace(a.PublicURL), "/")
	hb.AdvertisedAgentWSURL = strings.TrimSpace(a.AgentWSURL)
	hb.AdvertisedQuicAddr = strings.TrimSpace(a.QuicAddr)
	hb.AdvertisedPeerURL = strings.TrimRight(strings.TrimSpace(a.PeerURL), "/")
	hb.L4PortRange = strings.TrimSpace(a.L4PortRange)
	hb.ListenPort = ParseListenPort(a.ListenAddr)
	hb.HostIPs = hostIPs
}

// CollectAdvertisedHostIPs 复用公共 hostmetrics.CollectHostIPs 探测本机可达 IPv4 列表。
func CollectAdvertisedHostIPs() []string {
	return hostmetrics.CollectHostIPs()
}
