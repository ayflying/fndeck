package datapool

import (
	"net"
	"net/url"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// resolveManagedNodeHost 自动为托管数据节点/成员解析对外可达宿主机 IP：
// 1. 管理员显式指定 explicitHost 时直接校验沿用（向后兼容高级覆盖）；
// 2. 留空时从目标算力节点上报的隧道来源 IP 与宿主机多 IP 池中自动优选：
//    - 优先非回环的隧道直连来源 IP（Hub 实测可达，跨机房组网天然互通）；
//    - 当 Agent 与 Hub 同机导致来源 IP 为 127.0.0.1 时，优先匹配集群 Hub 同网段的组网/内网 IP，
//      再按「10.x 虚拟组网 > 192.168/172.16-31 内网 > 公网 IP」稳定选出唯一接入地址。
func resolveManagedNodeHost(agentNode *entity.Nodes, explicitHost string) (string, error) {
	if strings.TrimSpace(explicitHost) != "" {
		return sanitizeMemberHost(explicitHost)
	}
	if agentNode == nil {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "缺少目标算力节点，无法自动推导接入 IP")
	}

	hub := tunnel.DefaultHub()
	clientIP := strings.TrimSpace(hub.ClientIP(agentNode.NodeUid))
	hostIPs := hub.HostIPs(agentNode.NodeUid)
	hubRefIPs := extractHostIPsFromURLs(hub.PeerURLs())

	picked := pickOptimalAgentHost(clientIP, hostIPs, hubRefIPs)
	if picked == "" {
		return "", gerror.NewCodef(
			gcode.CodeBusinessValidationFailed,
			"算力节点「%s」尚未上报有效的非回环宿主机 IP，请在高级覆盖选项中手动指定接入 IP",
			agentNode.Name,
		)
	}
	return sanitizeMemberHost(picked)
}

// resolvePGPrimaryReplHost 自动解析 PG 从库流复制连接主库所用的主机 IP：
// - 显式指定 explicitReplHost 时优先使用；
// - 留空时若主库与从库分别位于两台托管算力节点且共享同一物理局域网 /24 网段，
//   自动优选主库的同局域网 IP 走千兆内网高速复制；否则返回空（沿用主库默认接入地址）。
func resolvePGPrimaryReplHost(members []v1.ManagedMemberMeta, replicaNodeUID, explicitReplHost string) string {
	if strings.TrimSpace(explicitReplHost) != "" {
		return strings.TrimSpace(explicitReplHost)
	}
	if strings.TrimSpace(replicaNodeUID) == "" {
		return ""
	}
	var primaryUID string
	for _, m := range members {
		if m.Role == "writer" && strings.TrimSpace(m.AgentNodeUid) != "" {
			primaryUID = strings.TrimSpace(m.AgentNodeUid)
			break
		}
	}
	if primaryUID == "" || strings.EqualFold(primaryUID, strings.TrimSpace(replicaNodeUID)) {
		return ""
	}
	hub := tunnel.DefaultHub()
	return findSharedLanPrimaryIP(hub.HostIPs(primaryUID), hub.HostIPs(replicaNodeUID))
}

// pickOptimalAgentHost 从单台算力节点的隧道来源 IP 与上报网卡 IP 池中选出最适合集群互通的主 IP。
func pickOptimalAgentHost(clientIP string, hostIPs, hubRefIPs []string) string {
	if isUsableClusterIP(clientIP) {
		return strings.TrimSpace(clientIP)
	}

	candidates := make([]string, 0, len(hostIPs))
	seen := make(map[string]struct{}, len(hostIPs))
	for _, raw := range hostIPs {
		ip := strings.TrimSpace(raw)
		if !isUsableClusterIP(ip) {
			continue
		}
		if _, ok := seen[ip]; ok {
			continue
		}
		seen[ip] = struct{}{}
		candidates = append(candidates, ip)
	}
	if len(candidates) == 0 {
		return ""
	}

	// 1. 若某候选 IP 与 Hub 自身对外通讯 IP 完全相同或同 /16 组网段（如 10.7.x.x），最优先确保跨机房互通
	for _, ip := range candidates {
		for _, ref := range hubRefIPs {
			if strings.EqualFold(ip, ref) {
				return ip
			}
		}
	}
	for _, ip := range candidates {
		for _, ref := range hubRefIPs {
			if sameIPv4Prefix16(ip, ref) {
				return ip
			}
		}
	}

	// 2. 否则按「虚拟组网/内网 10.x > 192.168/172.16-31 内网 > 公网 IP」排序
	bestIP := candidates[0]
	bestScore := ipPriorityScore(bestIP)
	for _, ip := range candidates[1:] {
		if sc := ipPriorityScore(ip); sc > bestScore {
			bestIP = ip
			bestScore = sc
		}
	}
	return bestIP
}

// findSharedLanPrimaryIP 查找主库与从库共享同一私有局域网 /24 网段时主库对应的局域网 IP。
func findSharedLanPrimaryIP(primaryIPs, replicaIPs []string) string {
	for _, pRaw := range primaryIPs {
		pIP := strings.TrimSpace(pRaw)
		if !isPhysicalLanIPv4(pIP) {
			continue
		}
		for _, rRaw := range replicaIPs {
			rIP := strings.TrimSpace(rRaw)
			if !isPhysicalLanIPv4(rIP) || strings.EqualFold(pIP, rIP) {
				continue
			}
			if sameIPv4Prefix24(pIP, rIP) {
				return pIP
			}
		}
	}
	return ""
}

func isUsableClusterIP(raw string) bool {
	ip := net.ParseIP(strings.TrimSpace(raw))
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return false
	}
	return true
}

func isPhysicalLanIPv4(raw string) bool {
	ip := net.ParseIP(strings.TrimSpace(raw)).To4()
	if ip == nil {
		return false
	}
	if ip[0] == 192 && ip[1] == 168 {
		return true
	}
	if ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31 {
		return true
	}
	return false
}

func ipPriorityScore(raw string) int {
	ip := net.ParseIP(strings.TrimSpace(raw)).To4()
	if ip == nil {
		return 10
	}
	// 虚拟组网（如 10.7.x.x）在多机房场景下具备全局互通性，优先于仅单机房可达的 192.168.x.x
	if ip[0] == 10 {
		if ip[1] == 7 {
			return 100
		}
		return 85
	}
	if ip[0] == 192 && ip[1] == 168 {
		return 70
	}
	if ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31 {
		return 60
	}
	return 50
}

func sameIPv4Prefix16(a, b string) bool {
	ia := net.ParseIP(strings.TrimSpace(a)).To4()
	ib := net.ParseIP(strings.TrimSpace(b)).To4()
	return ia != nil && ib != nil && ia[0] == ib[0] && ia[1] == ib[1]
}

func sameIPv4Prefix24(a, b string) bool {
	ia := net.ParseIP(strings.TrimSpace(a)).To4()
	ib := net.ParseIP(strings.TrimSpace(b)).To4()
	return ia != nil && ib != nil && ia[0] == ib[0] && ia[1] == ib[1] && ia[2] == ib[2]
}

func extractHostIPsFromURLs(urls []string) []string {
	out := make([]string, 0, len(urls))
	for _, raw := range urls {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil {
			continue
		}
		if h := strings.TrimSpace(u.Hostname()); isUsableClusterIP(h) {
			out = append(out, h)
		}
	}
	return out
}
