package hostmetrics

import (
	"net"
	"sort"
	"strings"
)

// virtualIfacePrefixes 列出常见容器/编排虚拟网卡前缀，避免把容器网桥 IP 当成宿主机可达地址上报。
var virtualIfacePrefixes = []string{
	"lo",
	"docker",
	"br-",
	"veth",
	"cni",
	"flannel",
	"calico",
	"kube",
	"virbr",
	"podman",
	"tunl",
	"dummy",
	"vxlan",
}

// IsVirtualOrContainerInterface 判断网卡名是否属于回环、Docker 网桥或 K8s CNI 虚拟接口。
func IsVirtualOrContainerInterface(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return true
	}
	for _, prefix := range virtualIfacePrefixes {
		if lower == prefix || strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// CollectHostIPs 采集当前宿主机物理网卡及组网网卡的可用 IPv4 地址（去重排序，自动剔除容器网桥与回环地址）。
// 仅作为前端快捷候选 IP 展示，由管理员人工按需选择，不自动变更任何连接路由。
func CollectHostIPs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := make(map[string]struct{})
	ips := make([]string, 0, 4)
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if IsVirtualOrContainerInterface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil {
				continue
			}
			v4 := ip.To4()
			if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() || v4.IsMulticast() || v4.IsUnspecified() {
				continue
			}
			s := v4.String()
			if _, ok := seen[s]; ok {
				continue
			}
			seen[s] = struct{}{}
			ips = append(ips, s)
		}
	}
	sort.Strings(ips)
	return ips
}
