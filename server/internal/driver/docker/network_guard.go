package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	fndeckEgressChain = "FNDECK-APP-EGRESS"
	fndeckInputChain  = "FNDECK-APP-INPUT"
	runtimeNonRootUID = 10001
	runtimeNonRootGID = 10001
	maxDepsDirBytes   = 256 << 20 // 单份依赖缓存目录上限 256MB，防装包写爆宿主机磁盘
)

// privateEgressDropCIDRs 定义禁止租户容器直接访问的宿主机/私网/元数据/组网网段。
var privateEgressDropCIDRs = []string{
	"10.0.0.0/8",
	"172.16.0.0/12",
	"192.168.0.0/16",
	"169.254.0.0/16",
	"100.64.0.0/10",
	"127.0.0.0/8",
}

type egressEndpoint struct {
	IP   string
	Port int
}

var (
	egressMu        sync.Mutex
	egressAllowMap  = make(map[string]egressEndpoint)
	egressWarnOnce  sync.Once
	egressLastState string
)

type dockerNetworkInspect struct {
	ID         string                 `json:"Id"`
	Name       string                 `json:"Name"`
	Options    map[string]string      `json:"Options"`
	Containers map[string]any         `json:"Containers"`
	IPAM       struct {
		Config []struct {
			Subnet string `json:"Subnet"`
		} `json:"Config"`
	} `json:"IPAM"`
}

// ensureIsolatedNetwork 创建或校验租户专用隔离网桥 fndeck-apps：
// 1. 强制开启 com.docker.network.bridge.enable_icc=false，彻底禁止同宿主机不同租户容器间直连互访；
// 2. 若旧网桥未禁用 ICC 且当前无挂载容器，自动重建以立即生效；
// 3. 在 Linux 且具备 iptables 权限时，自动同步 DOCKER-USER 出向私网封禁规则，阻止容器探测宿主机与内网服务。
func (d *Driver) ensureIsolatedNetwork(ctx context.Context) error {
	subnet, needCreate, err := d.inspectAppNetwork(ctx)
	if err != nil {
		needCreate = true
	}
	if needCreate {
		body := map[string]any{
			"Name":           defaultNetworkName,
			"Driver":         "bridge",
			"CheckDuplicate": true,
			"Options": map[string]string{
				"com.docker.network.bridge.enable_icc": "false",
			},
		}
		_, _, _ = d.dockerJSON(ctx, http.MethodPost, "/networks/create", body)
		subnet, _, _ = d.inspectAppNetwork(ctx)
	}
	if subnet != "" {
		d.registerAllowedEndpointsFromEnvAndURLs(d.hubWSURL, "")
		d.syncDockerEgressFirewall(subnet)
	}
	return nil
}

func (d *Driver) inspectAppNetwork(ctx context.Context) (subnet string, needRecreate bool, err error) {
	code, raw, err := d.dockerJSON(ctx, http.MethodGet, "/networks/"+defaultNetworkName, nil)
	if err != nil || code != http.StatusOK {
		return "", true, fmt.Errorf("inspect network status=%d err=%v", code, err)
	}
	var info dockerNetworkInspect
	if unmarshalErr := json.Unmarshal(raw, &info); unmarshalErr != nil {
		return "", false, unmarshalErr
	}
	for _, cfg := range info.IPAM.Config {
		if strings.TrimSpace(cfg.Subnet) != "" {
			subnet = strings.TrimSpace(cfg.Subnet)
			break
		}
	}
	iccVal := strings.ToLower(strings.TrimSpace(info.Options["com.docker.network.bridge.enable_icc"]))
	if iccVal != "false" {
		if len(info.Containers) == 0 {
			_, _, _ = d.dockerJSON(ctx, http.MethodDelete, "/networks/"+info.ID, nil)
			return "", true, nil
		}
		fmt.Printf("安全提示：现有 Docker 网桥 %s 未禁用容器间互通（enable_icc=false），因当前仍有 %d 个关联容器暂未自动重建；清理或重启相关容器后重启 Agent 即可自动切换为 ICC 隔离网桥\n", defaultNetworkName, len(info.Containers))
	}
	return subnet, false, nil
}

// syncEgressForSpec 在下发或重建应用容器前，将其声明的受控数据面地址（FNDECK_DATA_URL / DATABASE_URL）
// 以及超管托管数据节点（含 PG 只读从库、外部托管 Redis）精确放行至宿主机 DOCKER-USER 白名单，
// 确保封禁整个内网段的同时不影响应用调用内置数据 API 与托管数据服务。
func (d *Driver) syncEgressForSpec(ctx context.Context, spec tunnel.ReleaseSpec) {
	d.registerAllowedEndpointsFromEnvAndURLs(
		spec.EnvVars["FNDECK_DATA_URL"],
		spec.EnvVars["DATABASE_URL"],
	)
	if len(spec.AllowedEgressEndpoints) > 0 {
		d.registerAllowedHostPorts(spec.AllowedEgressEndpoints...)
	}
	subnet, _, err := d.inspectAppNetwork(ctx)
	if err == nil && subnet != "" {
		d.syncDockerEgressFirewall(subnet)
	}
}

// registerAllowedHostPorts 将受控的 host:port（支持 IPv4 与内网域名解析）加入 DOCKER-USER 放行集合。
func (d *Driver) registerAllowedHostPorts(items ...string) {
	egressMu.Lock()
	defer egressMu.Unlock()
	for _, raw := range items {
		addHostPortLocked(raw)
	}
}

func addHostPortLocked(raw string) {
	item := strings.TrimSpace(raw)
	if item == "" {
		return
	}
	host, portStr, err := net.SplitHostPort(item)
	if err != nil {
		return
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			key := fmt.Sprintf("%s:%d", ip4.String(), port)
			egressAllowMap[key] = egressEndpoint{IP: ip4.String(), Port: port}
		}
		return
	}
	if ips, err := net.LookupIP(host); err == nil {
		for _, ip := range ips {
			if ip4 := ip.To4(); ip4 != nil && isPrivateOrLocalIPv4(ip4) {
				key := fmt.Sprintf("%s:%d", ip4.String(), port)
				egressAllowMap[key] = egressEndpoint{IP: ip4.String(), Port: port}
			}
		}
	}
}

func (d *Driver) registerAllowedEndpointsFromEnvAndURLs(urls ...string) {
	egressMu.Lock()
	defer egressMu.Unlock()

	addURL := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return
		}
		port := 0
		if pStr := u.Port(); pStr != "" {
			port, _ = strconv.Atoi(pStr)
		} else {
			switch strings.ToLower(u.Scheme) {
			case "http", "ws":
				port = 80
			case "https", "wss":
				port = 443
			case "postgres", "postgresql":
				port = 5432
			case "redis", "rediss":
				port = 6379
			}
		}
		if port <= 0 || port > 65535 {
			return
		}
		host := u.Hostname()
		if ip := net.ParseIP(host); ip != nil {
			if ip4 := ip.To4(); ip4 != nil && isPrivateOrLocalIPv4(ip4) {
				key := fmt.Sprintf("%s:%d", ip4.String(), port)
				egressAllowMap[key] = egressEndpoint{IP: ip4.String(), Port: port}
			}
			return
		}
		if ips, err := net.LookupIP(host); err == nil {
			for _, ip := range ips {
				if ip4 := ip.To4(); ip4 != nil && isPrivateOrLocalIPv4(ip4) {
					key := fmt.Sprintf("%s:%d", ip4.String(), port)
					egressAllowMap[key] = egressEndpoint{IP: ip4.String(), Port: port}
				}
			}
		}
	}

	for _, u := range urls {
		addURL(u)
	}

	// 支持节点管理员通过 FNDECK_EGRESS_ALLOW_ENDPOINTS="10.7.122.184:18000,10.7.122.243:15435,pg-ro.internal:5432"
	// 显式追加内网放行白名单（同时支持 IP:Port 与内网域名:Port，仅限宿主机管理员通过 Agent 环境变量配置，严禁普通租户越权修改）
	if rawExtra := strings.TrimSpace(os.Getenv("FNDECK_EGRESS_ALLOW_ENDPOINTS")); rawExtra != "" {
		for _, item := range strings.Split(rawExtra, ",") {
			addHostPortLocked(item)
		}
	}
}

func (d *Driver) syncDockerEgressFirewall(subnet string) {
	if runtime.GOOS != "linux" {
		return
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("FNDECK_BLOCK_PRIVATE_EGRESS")), "false") {
		return
	}
	iptablesBin := resolveIptablesBinary()
	if iptablesBin == "" {
		return
	}

	egressMu.Lock()
	keys := make([]string, 0, len(egressAllowMap))
	for k := range egressAllowMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	endpoints := make([]egressEndpoint, 0, len(keys))
	for _, k := range keys {
		endpoints = append(endpoints, egressAllowMap[k])
	}
	stateKey := iptablesBin + "|" + subnet + "|" + strings.Join(keys, ",")
	if stateKey == egressLastState {
		egressMu.Unlock()
		return
	}
	egressMu.Unlock()

	if err := applyIptablesEgressRules(iptablesBin, subnet, endpoints); err != nil {
		egressWarnOnce.Do(func() {
			fmt.Printf("安全提示：同步宿主机容器隔离防火墙规则未生效（%v）。如需彻底阻断容器访问宿主机与内网服务，请确保 fndeck-agent 具备 network_mode: host 与 cap_add: [NET_ADMIN]\n", err)
		})
		return
	}

	egressMu.Lock()
	egressLastState = stateKey
	egressMu.Unlock()
}

// resolveIptablesBinary 自动匹配宿主机 Docker 实际使用的内核后端（iptables-nft 或 iptables-legacy）：
// 优先选择已存在 DOCKER-USER 链的后端，彻底避免 Alpine(nft) 与老宿主机(legacy) 写进不同规则表导致防火墙失效。
func resolveIptablesBinary() string {
	candidates := []string{"iptables", "iptables-nft", "iptables-legacy"}
	var firstFound string
	for _, name := range candidates {
		bin, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		if firstFound == "" {
			firstFound = bin
		}
		if exec.Command(bin, "-L", "DOCKER-USER", "-n").Run() == nil {
			return bin
		}
	}
	return firstFound
}

func applyIptablesEgressRules(iptablesBin, subnet string, allowed []egressEndpoint) error {
	run := func(args ...string) error {
		cmd := exec.Command(iptablesBin, args...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s %s: %v (%s)", iptablesBin, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return nil
	}

	// 1. 创建或清空专用链
	_ = run("-N", fndeckEgressChain)
	if err := run("-F", fndeckEgressChain); err != nil {
		return err
	}
	// 2. 放行已建立/关联连接的回包，确保入口代理与正常外网访问回包不受影响
	if err := run("-A", fndeckEgressChain, "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-j", "RETURN"); err != nil {
		return err
	}
	// 3. 精确放行受控的 Hub 数据面接口与独立 PG 节点 IP:Port
	for _, ep := range allowed {
		if err := run("-A", fndeckEgressChain, "-d", ep.IP, "-p", "tcp", "--dport", strconv.Itoa(ep.Port), "-j", "RETURN"); err != nil {
			return err
		}
	}
	// 4. 阻断所有私网、宿主机回环、Link-Local（云厂商元数据）及 CGNAT/P2P 组网段
	for _, cidr := range privateEgressDropCIDRs {
		if err := run("-A", fndeckEgressChain, "-d", cidr, "-j", "DROP"); err != nil {
			return err
		}
	}
	// 5. 其余公网出向流量放行
	if err := run("-A", fndeckEgressChain, "-j", "RETURN"); err != nil {
		return err
	}
	// 6. 优先挂载到 DOCKER-USER 首位；若宿主机 Docker 禁用了 iptables（无 DOCKER-USER 链），自动回落至内核 FORWARD 链首位，
	// 确保即使宿主机未开启 ufw/firewalld 也能生效。
	forwardTarget := "DOCKER-USER"
	if run("-L", "DOCKER-USER", "-n") != nil {
		forwardTarget = "FORWARD"
	}
	if err := run("-C", forwardTarget, "-s", subnet, "-j", fndeckEgressChain); err != nil {
		if insErr := run("-I", forwardTarget, "1", "-s", subnet, "-j", fndeckEgressChain); insErr != nil {
			return insErr
		}
	}

	// 7. 同步加固 Linux INPUT 链（FNDECK-APP-INPUT）：
	// DOCKER-USER 仅作用于 FORWARD 转发流量，无法拦住容器直接访问宿主机自身 IP（如网桥网关 172.x.0.1 或宿主机 0.0.0.0 监听端口，
	// 如宿主机 SSH、托管 PG/Redis 映射端口、NAS 管理后台等）。通过 INPUT 链仅放行回包、宿主机 DNS(53) 与显式白名单端点，
	// 其余所有容器直连宿主机本地端口的探测一律 DROP，彻底封死横向探测宿主机服务。
	_ = run("-N", fndeckInputChain)
	if err := run("-F", fndeckInputChain); err != nil {
		return err
	}
	if err := run("-A", fndeckInputChain, "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-j", "RETURN"); err != nil {
		return err
	}
	// 放行 Docker 内嵌 DNS 与宿主机本地 DNS 解析端口（UDP/TCP 53），保证外网域名解析正常
	if err := run("-A", fndeckInputChain, "-p", "udp", "--dport", "53", "-j", "RETURN"); err != nil {
		return err
	}
	if err := run("-A", fndeckInputChain, "-p", "tcp", "--dport", "53", "-j", "RETURN"); err != nil {
		return err
	}
	// 精确放行与宿主机同机的白名单端点（例如 Hub 数据面接口或显式授权的独立 PG 端口）
	for _, ep := range allowed {
		if err := run("-A", fndeckInputChain, "-d", ep.IP, "-p", "tcp", "--dport", strconv.Itoa(ep.Port), "-j", "RETURN"); err != nil {
			return err
		}
	}
	if err := run("-A", fndeckInputChain, "-j", "DROP"); err != nil {
		return err
	}
	if err := run("-C", "INPUT", "-s", subnet, "-j", fndeckInputChain); err != nil {
		if insErr := run("-I", "INPUT", "1", "-s", subnet, "-j", fndeckInputChain); insErr != nil {
			return insErr
		}
	}
	return nil
}

func isPrivateOrLocalIPv4(ip4 net.IP) bool {
	if ip4 == nil {
		return false
	}
	if ip4.IsPrivate() || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() || ip4.IsLinkLocalMulticast() {
		return true
	}
	// 100.64.0.0/10 (CGNAT / P2P overlay)
	return ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127
}
