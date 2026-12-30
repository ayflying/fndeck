package tunnel

import (
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/ayflying/fndeck/server/internal/netpool"
)

// 边缘网关握手时向 Hub 主动上报自身编排配置与自动发现地址的请求头。
// 在 WebSocket 建连瞬间即携带，避免等待首次心跳才触发 Agent 调度。
const (
	HeaderGwPublicURL  = "X-Gateway-Public-URL"
	HeaderGwAgentWSURL = "X-Gateway-Agent-WS-URL"
	HeaderGwPeerURL    = "X-Gateway-Peer-URL"
	HeaderGwListenPort = "X-Gateway-Listen-Port"
	HeaderGwHostIPs    = "X-Gateway-Host-IPs"
)

// GatewayEndpointSource 标识边缘网关最终生效数据隧道地址的来源，便于控制台可视化排障。
const (
	GatewaySourceManual   = "manual"   // 管理员在控制台显式填写覆盖
	GatewaySourceReported = "reported" // 网关通过容器编排环境变量（FNDECK_PUBLIC_URL / FNDECK_AGENT_WS_URL）主动上报
	GatewaySourceAuto     = "auto"     // 网关本机网卡 IP / 握手源 IP + 监听端口自动发现
)

// GatewayAdvertisedEndpoint 描述边缘网关在握手或心跳中上报的编排地址与本机自动发现信息。
type GatewayAdvertisedEndpoint struct {
	PublicURL  string
	AgentWSURL string
	PeerURL    string
	ListenPort int
	HostIPs    []string
}

// ParseGatewayAdvertisedHeaders 从边缘网关 WebSocket 握手请求头解析编排上报与网卡探测信息。
func ParseGatewayAdvertisedHeaders(h http.Header) GatewayAdvertisedEndpoint {
	if h == nil {
		return GatewayAdvertisedEndpoint{}
	}
	port, _ := strconv.Atoi(strings.TrimSpace(h.Get(HeaderGwListenPort)))
	if port < 0 || port > 65535 {
		port = 0
	}
	var hostIPs []string
	if raw := strings.TrimSpace(h.Get(HeaderGwHostIPs)); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if ip := strings.TrimSpace(part); ip != "" {
				hostIPs = append(hostIPs, ip)
			}
		}
	}
	return GatewayAdvertisedEndpoint{
		PublicURL:  strings.TrimRight(strings.TrimSpace(h.Get(HeaderGwPublicURL)), "/"),
		AgentWSURL: strings.TrimSpace(h.Get(HeaderGwAgentWSURL)),
		PeerURL:    strings.TrimRight(strings.TrimSpace(h.Get(HeaderGwPeerURL)), "/"),
		ListenPort: port,
		HostIPs:    hostIPs,
	}
}

// ResolveEffectiveGatewayMeta 综合控制台手动覆盖、网关编排上报与本机自动发现，计算最终下发给 Agent 的生效地址。
// 优先级设计：
// 1. 控制台手动填写（manual.AgentWSURL）：保留最高优先级，便于管理员在多网段/NAT 环境下定向覆盖；
// 2. 网关容器编排显式上报（FNDECK_AGENT_WS_URL > FNDECK_PUBLIC_URL 自动推导 ws/wss + /agent/connect）；
// 3. 网关自动发现（HostIPs 优选公网/组网/局域网 IP > Hub 观测到的非回环 clientIP，拼装 ListenPort）。
func ResolveEffectiveGatewayMeta(
	manual AssignedGateway,
	adv GatewayAdvertisedEndpoint,
	clientIP string,
) (effective AssignedGateway, source string) {
	effective = manual
	effective.AgentWSURL = ""
	effective.PeerURL = ""

	switch {
	case strings.TrimSpace(manual.AgentWSURL) != "":
		effective.AgentWSURL = DeriveAgentWSFromBaseURL(manual.AgentWSURL)
		source = GatewaySourceManual
	case strings.TrimSpace(adv.AgentWSURL) != "":
		effective.AgentWSURL = DeriveAgentWSFromBaseURL(adv.AgentWSURL)
		source = GatewaySourceReported
	case strings.TrimSpace(adv.PublicURL) != "":
		effective.AgentWSURL = DeriveAgentWSFromBaseURL(adv.PublicURL)
		source = GatewaySourceReported
	default:
		if autoIP := pickPreferredGatewayIP(adv.HostIPs); autoIP != "" && adv.ListenPort > 0 {
			effective.AgentWSURL = buildWSURLFromHostPort(autoIP, adv.ListenPort)
			source = GatewaySourceAuto
		} else if fallbackIP := sanitizeFallbackClientIP(clientIP); fallbackIP != "" && adv.ListenPort > 0 {
			effective.AgentWSURL = buildWSURLFromHostPort(fallbackIP, adv.ListenPort)
			source = GatewaySourceAuto
		}
	}

	// 跨网关一跳兜底 PeerURL 优先级：控制台手动覆盖 > 编排 FNDECK_PEER_URL > 编排 FNDECK_PUBLIC_URL > 由生效 AgentWSURL 反推。
	switch {
	case strings.TrimSpace(manual.PeerURL) != "":
		effective.PeerURL = normalizeHTTPBaseURL(manual.PeerURL)
	case strings.TrimSpace(adv.PeerURL) != "":
		effective.PeerURL = normalizeHTTPBaseURL(adv.PeerURL)
	case strings.TrimSpace(adv.PublicURL) != "":
		effective.PeerURL = normalizeHTTPBaseURL(adv.PublicURL)
	case effective.AgentWSURL != "":
		effective.PeerURL = derivePeerHTTPFromWS(effective.AgentWSURL)
	}
	// 汇总该边缘网关全部可用数据隧道候选地址（主地址 + 编排显式地址 + 网关上报多网卡 IP 池 + 观测源 IP），
	// 供不同网段的算力节点 Agent 通过 netpool 并发竞速择优（同局域网走 <1ms 内网、跨网走虚拟组网、异网兜底公网）。
	var poolInputs []string
	if effective.AgentWSURL != "" {
		poolInputs = append(poolInputs, effective.AgentWSURL)
	}
	if strings.TrimSpace(adv.AgentWSURL) != "" {
		poolInputs = append(poolInputs, DeriveAgentWSFromBaseURL(adv.AgentWSURL))
	}
	if strings.TrimSpace(adv.PublicURL) != "" {
		poolInputs = append(poolInputs, DeriveAgentWSFromBaseURL(adv.PublicURL))
	}
	if adv.ListenPort > 0 && len(adv.HostIPs) > 0 {
		poolInputs = append(poolInputs, netpool.BuildHostEndpoints("ws", adv.HostIPs, adv.ListenPort, "/agent/connect")...)
	}
	if fallbackIP := sanitizeFallbackClientIP(clientIP); fallbackIP != "" && adv.ListenPort > 0 {
		poolInputs = append(poolInputs, buildWSURLFromHostPort(fallbackIP, adv.ListenPort))
	}
	effective.AgentWSURLs = netpool.MergeEndpoints(poolInputs)
	return effective, source
}

// DeriveAgentWSFromBaseURL 将公网 HTTP(S) 入口、裸域名/IP 或已有 WS(S) 地址规范化为 /agent/connect WebSocket 地址。
func DeriveAgentWSFromBaseURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	candidate := raw
	if !strings.Contains(candidate, "://") {
		candidate = "http://" + candidate
	}
	u, err := url.Parse(candidate)
	if err != nil || strings.TrimSpace(u.Host) == "" {
		return raw
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "wss":
		u.Scheme = "wss"
	default:
		u.Scheme = "ws"
	}
	path := strings.TrimRight(u.Path, "/")
	if path == "" {
		u.Path = "/agent/connect"
	} else if !strings.HasSuffix(path, "/agent/connect") {
		u.Path = path + "/agent/connect"
	} else {
		u.Path = path
	}
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func normalizeHTTPBaseURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	candidate := raw
	if !strings.Contains(candidate, "://") {
		candidate = "http://" + candidate
	}
	u, err := url.Parse(candidate)
	if err != nil || strings.TrimSpace(u.Host) == "" {
		return strings.TrimRight(raw, "/")
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "wss":
		u.Scheme = "https"
	default:
		u.Scheme = "http"
	}
	u.Path = strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/agent/connect")
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/")
}

func derivePeerHTTPFromWS(wsURL string) string {
	return normalizeHTTPBaseURL(wsURL)
}

func buildWSURLFromHostPort(ip string, port int) string {
	return "ws://" + net.JoinHostPort(ip, strconv.Itoa(port)) + "/agent/connect"
}

// pickPreferredGatewayIP 从网关上报的本机网卡 IPv4 列表中优选最适合 Agent 建连的地址。
// 排序权重：公网 IP > P2P/组网段（100.64.0.0/10、10.0.0.0/8）> 常见局域网（192.168.0.0/16）> 172.16.0.0/12（避免容器网桥误抢占）。
func pickPreferredGatewayIP(hostIPs []string) string {
	type scoredIP struct {
		ip   string
		rank int
	}
	candidates := make([]scoredIP, 0, len(hostIPs))
	for _, raw := range hostIPs {
		parsed := net.ParseIP(strings.TrimSpace(raw))
		if parsed == nil {
			continue
		}
		v4 := parsed.To4()
		if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() || v4.IsMulticast() || v4.IsUnspecified() {
			continue
		}
		candidates = append(candidates, scoredIP{
			ip:   v4.String(),
			rank: classifyIPv4Rank(v4),
		})
	}
	if len(candidates) == 0 {
		return ""
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].rank != candidates[j].rank {
			return candidates[i].rank < candidates[j].rank
		}
		return candidates[i].ip < candidates[j].ip
	})
	return candidates[0].ip
}

func classifyIPv4Rank(v4 net.IP) int {
	switch {
	case v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127:
		return 2 // CGNAT / Tailscale 等虚拟组网地址
	case v4[0] == 10:
		return 2 // 10.0.0.0/8 内网或 P2P 专线
	case v4[0] == 192 && v4[1] == 168:
		return 3 // 常见家庭/办公局域网
	case v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31:
		return 4 // 容器默认网桥高发网段，优先级最低
	default:
		return 1 // 公网直连 IP，最高优先级
	}
}

func sanitizeFallbackClientIP(clientIP string) string {
	ip := net.ParseIP(strings.TrimSpace(clientIP))
	if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() {
		return ""
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.String()
}
