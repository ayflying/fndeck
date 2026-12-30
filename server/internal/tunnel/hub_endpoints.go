package tunnel

import (
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/ayflying/fndeck/server/internal/hostmetrics"
	"github.com/ayflying/fndeck/server/internal/netpool"
)

// ResolveHubListenPort 解析当前 Hub 对外监听或宿主机映射的端口号，用于结合宿主机网卡自动生成 PeerURL 池。
// 优先级：FNDECK_ADVERTISE_PORT > FNDECK_LISTEN_ADDR > GF_SERVER_ADDRESS > 默认 8000。
func ResolveHubListenPort() int {
	if raw := strings.TrimSpace(os.Getenv("FNDECK_ADVERTISE_PORT")); raw != "" {
		if p, err := strconv.Atoi(raw); err == nil && p > 0 && p <= 65535 {
			return p
		}
	}
	for _, key := range []string{"FNDECK_LISTEN_ADDR", "GF_SERVER_ADDRESS"} {
		if p := parsePortFromListenAddr(os.Getenv(key)); p > 0 {
			return p
		}
	}
	return 8000
}

// CollectSelfHubPeerURLs 汇总本 Hub 实例对外可达的全部 HTTP 通讯地址池：
// 1. 显式 FNDECK_HUB_PEER_URL（支持逗号分隔多个地址，兼容既有配置与 bridge 端口映射）；
// 2. 自动采集宿主机有效物理局域网 IP + 虚拟组网 IP（如 10.7.x.x）+ 监听端口；
// 3. 当检测到当前运行在典型 Docker bridge 容器内（仅可见单个 172.16-31.x 容器内 IP）时，
//    自动跳过该不可跨机访问的容器内网 IP，避免污染其他节点与控制台视图。
func CollectSelfHubPeerURLs() []string {
	explicit := netpool.NormalizeURLs(
		[]string{os.Getenv("FNDECK_HUB_PEER_URL")},
		netpool.SchemeHTTP,
		"",
		false,
	)

	ips := hostmetrics.CollectHostIPs()
	if isLikelyDockerBridgeOnlyIPs(ips) {
		return explicit
	}

	port := ResolveHubListenPort()
	// 若显式配置了外部映射端口（如 bridge 下 FNDECK_HUB_PEER_URL=http://10.7.122.184:18000，而容器内监听 8000），
	// 自动沿用显式端口，避免自动发现拼出不可达的 :8000。
	if len(explicit) > 0 && strings.TrimSpace(os.Getenv("FNDECK_ADVERTISE_PORT")) == "" {
		if epPort := parsePortFromURL(explicit[0]); epPort > 0 {
			port = epPort
		}
	}
	autoURLs := netpool.BuildHostEndpoints("http", ips, port, "")
	return netpool.MergeEndpoints(explicit, autoURLs)
}

// PrimaryHubPeerURL 返回本 Hub 在集群注册表中的主通讯地址与稳定成员 ID。
func PrimaryHubPeerURL() string {
	urls := CollectSelfHubPeerURLs()
	if len(urls) == 0 {
		return ""
	}
	return urls[0]
}

// isLikelyDockerBridgeOnlyIPs 判断当前进程是否运行在默认 Docker bridge 容器内：
// 容器内存在 /.dockerenv 且仅可见单个 172.16.0.0/12 私有地址时，该地址通常仅本机网桥有效，不应作为跨机 Peer 上报。
func isLikelyDockerBridgeOnlyIPs(ips []string) bool {
	if len(ips) == 0 {
		return true
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		return false
	}
	if len(ips) > 1 {
		return false
	}
	ip := net.ParseIP(ips[0]).To4()
	return ip != nil && ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31
}

func parsePortFromListenAddr(addr string) int {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return 0
	}
	if _, portStr, err := net.SplitHostPort(addr); err == nil {
		if p, pErr := strconv.Atoi(portStr); pErr == nil && p > 0 && p <= 65535 {
			return p
		}
	}
	if strings.HasPrefix(addr, ":") {
		if p, err := strconv.Atoi(strings.TrimPrefix(addr, ":")); err == nil && p > 0 && p <= 65535 {
			return p
		}
	}
	return 0
}

func parsePortFromURL(raw string) int {
	addr := netpool.ExtractDialAddr(raw)
	if addr == "" {
		return 0
	}
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p <= 0 || p > 65535 {
		return 0
	}
	return p
}
