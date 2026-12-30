// Package netpool 提供全网复用的多 IP/多地址端点池、并发 TCP 竞速择优（Happy Eyeballs）
// 与短期失败冷却故障转移能力，统一服务于 Hub 互访、Agent→Hub、Gateway→Hub、
// Agent→Gateway 数据隧道以及新 Hub 一次性入群引导。
package netpool

import (
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
)

// SchemeMode 指定端点规范化时的目标协议族。
type SchemeMode int

const (
	// SchemeKeep 保留原合法协议（http/https/ws/wss）。
	SchemeKeep SchemeMode = iota
	// SchemeHTTP 统一转换为 http/https（ws→http，wss→https）。
	SchemeHTTP
	// SchemeWS 统一转换为 ws/wss（http→ws，https→wss）。
	SchemeWS
)

// SplitEndpointList 解析逗号、分号或空白分隔的多个地址字符串。
func SplitEndpointList(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
}

// NormalizeURL 按目标协议族和默认路径规范化单个 URL；
// 当 rejectLocalOnly 为 true 时，自动剔除仅单机/容器内网有效的 hub 别名、localhost 与回环 IP。
func NormalizeURL(raw string, mode SchemeMode, defaultPath string, rejectLocalOnly bool) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	switch mode {
	case SchemeHTTP:
		switch scheme {
		case "http", "https":
		case "ws":
			scheme = "http"
		case "wss":
			scheme = "https"
		default:
			return ""
		}
	case SchemeWS:
		switch scheme {
		case "ws", "wss":
		case "http":
			scheme = "ws"
		case "https":
			scheme = "wss"
		default:
			return ""
		}
	default:
		if scheme != "http" && scheme != "https" && scheme != "ws" && scheme != "wss" {
			return ""
		}
	}
	u.Scheme = scheme

	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return ""
	}
	if rejectLocalOnly && isLocalOnlyHost(host) {
		return ""
	}

	if defaultPath != "" && (strings.TrimSpace(u.Path) == "" || u.Path == "/") {
		if !strings.HasPrefix(defaultPath, "/") {
			defaultPath = "/" + defaultPath
		}
		u.Path = defaultPath
	} else if defaultPath == "" {
		u.Path = strings.TrimRight(u.Path, "/")
	}
	u.Fragment = ""
	return u.String()
}

// NormalizeURLs 批量规范化并保序去重地址列表（每项支持逗号分隔）。
func NormalizeURLs(raws []string, mode SchemeMode, defaultPath string, rejectLocalOnly bool) []string {
	seen := make(map[string]struct{}, len(raws))
	out := make([]string, 0, len(raws))
	for _, r := range raws {
		for _, item := range SplitEndpointList(r) {
			norm := NormalizeURL(item, mode, defaultPath, rejectLocalOnly)
			if norm == "" {
				continue
			}
			if _, ok := seen[norm]; ok {
				continue
			}
			seen[norm] = struct{}{}
			out = append(out, norm)
		}
	}
	return out
}

// BuildHostEndpoints 将宿主机采集到的有效 IPv4 列表与监听端口拼接为有序候选地址池。
// 排序原则：私网/组网直连 IP 优先，其次按字典序稳定排列，便于不同拓扑节点均拿到确定顺序。
func BuildHostEndpoints(scheme string, ips []string, port int, path string) []string {
	if port <= 0 || port > 65535 || len(ips) == 0 {
		return nil
	}
	scheme = strings.ToLower(strings.TrimSpace(scheme))
	if scheme == "" {
		scheme = "http"
	}
	if path != "" && !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	cleanIPs := make([]string, 0, len(ips))
	seenIP := make(map[string]struct{}, len(ips))
	for _, raw := range ips {
		ip := net.ParseIP(strings.TrimSpace(raw))
		if ip == nil {
			continue
		}
		v4 := ip.To4()
		if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() || v4.IsMulticast() || v4.IsUnspecified() {
			continue
		}
		s := v4.String()
		if _, ok := seenIP[s]; ok {
			continue
		}
		seenIP[s] = struct{}{}
		cleanIPs = append(cleanIPs, s)
	}
	sort.Slice(cleanIPs, func(i, j int) bool {
		pi, pj := ipSortPriority(cleanIPs[i]), ipSortPriority(cleanIPs[j])
		if pi != pj {
			return pi < pj
		}
		return cleanIPs[i] < cleanIPs[j]
	})

	out := make([]string, 0, len(cleanIPs))
	for _, ipStr := range cleanIPs {
		out = append(out, fmt.Sprintf("%s://%s:%d%s", scheme, ipStr, port, path))
	}
	return out
}

// MergeEndpoints 保序去重合并多组候选地址。
func MergeEndpoints(groups ...[]string) []string {
	total := 0
	for _, g := range groups {
		total += len(g)
	}
	seen := make(map[string]struct{}, total)
	out := make([]string, 0, total)
	for _, g := range groups {
		for _, item := range g {
			s := strings.TrimSpace(item)
			if s == "" {
				continue
			}
			if _, ok := seen[s]; ok {
				continue
			}
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}

// ExtractDialAddr 从完整 URL 或 host:port 字符串中提取可供 net.Dial 使用的 TCP 地址。
func ExtractDialAddr(endpoint string) string {
	raw := strings.TrimSpace(endpoint)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		if _, _, err := net.SplitHostPort(raw); err == nil {
			return raw
		}
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	if _, _, err := net.SplitHostPort(u.Host); err == nil {
		return u.Host
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "wss":
		return net.JoinHostPort(u.Hostname(), "443")
	case "http", "ws":
		return net.JoinHostPort(u.Hostname(), "80")
	default:
		return ""
	}
}

func isLocalOnlyHost(host string) bool {
	return host == "hub" ||
		host == "postgres" ||
		host == "redis" ||
		host == "localhost" ||
		host == "127.0.0.1" ||
		host == "::1" ||
		host == "0.0.0.0"
}

// ipSortPriority 为自动发现 IP 定义默认展示与探测偏好：
// 0 = 常见虚拟组网网段（10.x / 100.64.x，跨机直连最稳），1 = 局域网 192.168.x / 172.x，2 = 公网 IP。
// 注意：建连时实际由并发竞速 RaceFastest 按实测 RTT 决定胜出者，此处仅影响静态顺序。
func ipSortPriority(ipStr string) int {
	ip := net.ParseIP(ipStr).To4()
	if ip == nil {
		return 3
	}
	if ip[0] == 10 || (ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127) {
		return 0
	}
	if (ip[0] == 192 && ip[1] == 168) || (ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31) {
		return 1
	}
	return 2
}
