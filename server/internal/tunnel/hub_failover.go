package tunnel

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// HubEndpointPool 维护 Agent / 边缘网关可用的多 Hub 隧道入口池，支持：
// 1. 启动时通过 FNDECK_HUB_WS_URL 配置单个或多个（逗号分隔）入口地址；
// 2. 运行期自动接收 Hub 心跳下发的集群在线副本列表（FNDECK_HUB_PEER_URL）；
// 3. 当前 Hub 断线或升级排空时，优先在 300ms 内快速故障转移至下一个健康备用 Hub，
//    仅当一整轮全部候选 Hub 均不可达时才进入指数退避，实现秒级无感接力。
type HubEndpointPool struct {
	mu           sync.Mutex
	defaultPath  string
	configured   []string
	discovered   []string
	currentIndex int
	triedInRound int
	lastSynced   string
}

// NewHubEndpointPool 解析初始 Hub 地址串并构建多 Hub 故障转移端点池。
func NewHubEndpointPool(rawURLs, defaultPath string) *HubEndpointPool {
	return &HubEndpointPool{
		defaultPath: defaultPath,
		configured:  ParseHubWSURLs(rawURLs, defaultPath),
	}
}

// ParseHubWSURLs 解析逗号或空白分隔的一个或多个 Hub 地址，统一规范化为 ws:// 或 wss:// 完整隧道地址。
func ParseHubWSURLs(raw, defaultPath string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	seen := make(map[string]struct{}, len(fields))
	out := make([]string, 0, len(fields))
	for _, item := range fields {
		norm := normalizeHubWSURL(item, defaultPath, false)
		if norm == "" {
			continue
		}
		if _, ok := seen[norm]; ok {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out
}

// DerivePeerWSURL 将集群内 Hub 登记的 HTTP PeerURL（如 http://10.7.204.166:18001）
// 转换为跨机可达的 WebSocket 隧道地址；过滤仅容器内或本机回环有效的地址，防止污染跨机节点。
func DerivePeerWSURL(peerHTTPURL, defaultPath string) string {
	return normalizeHubWSURL(peerHTTPURL, defaultPath, true)
}

func normalizeHubWSURL(raw, defaultPath string, rejectLocalOnly bool) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
		u.Scheme = strings.ToLower(u.Scheme)
	default:
		return ""
	}
	if rejectLocalOnly {
		host := strings.ToLower(strings.TrimSpace(u.Hostname()))
		if host == "" || host == "hub" || host == "localhost" || host == "127.0.0.1" || host == "::1" {
			return ""
		}
	}
	if strings.TrimSpace(u.Path) == "" || u.Path == "/" {
		if defaultPath != "" {
			if !strings.HasPrefix(defaultPath, "/") {
				defaultPath = "/" + defaultPath
			}
			u.Path = defaultPath
		}
	}
	u.Fragment = ""
	return u.String()
}

// UpdateDiscovered 更新从 Hub 心跳回执同步来的集群在线 Hub 列表；返回是否有变化及当前候选总数。
func (p *HubEndpointPool) UpdateDiscovered(peerHTTPURLs []string) (changed bool, total int) {
	if p == nil {
		return false, 0
	}
	seen := make(map[string]struct{}, len(peerHTTPURLs))
	next := make([]string, 0, len(peerHTTPURLs))
	for _, raw := range peerHTTPURLs {
		wsURL := DerivePeerWSURL(raw, p.defaultPath)
		if wsURL == "" {
			continue
		}
		if _, ok := seen[wsURL]; ok {
			continue
		}
		seen[wsURL] = struct{}{}
		next = append(next, wsURL)
	}
	sort.Strings(next)
	sig := strings.Join(next, ",")

	p.mu.Lock()
	defer p.mu.Unlock()
	if sig != p.lastSynced {
		p.discovered = next
		p.lastSynced = sig
		changed = true
	}
	return changed, len(p.mergedLocked())
}

// Candidates 返回合并初始配置与动态发现后的去重有序 Hub 隧道地址列表。
func (p *HubEndpointPool) Candidates() []string {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mergedLocked()
}

func (p *HubEndpointPool) mergedLocked() []string {
	seen := make(map[string]struct{}, len(p.configured)+len(p.discovered))
	out := make([]string, 0, len(p.configured)+len(p.discovered))
	for _, u := range p.configured {
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	for _, u := range p.discovered {
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	return out
}

// NextTarget 返回本次建连应当拨号的目标 Hub 地址。
func (p *HubEndpointPool) NextTarget() string {
	if p == nil {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	all := p.mergedLocked()
	if len(all) == 0 {
		return ""
	}
	if p.currentIndex < 0 || p.currentIndex >= len(all) {
		p.currentIndex = 0
	}
	return all[p.currentIndex]
}

// MarkConnected 在某个 Hub 成功建立会话后重置当前轮次计数，保留该 Hub 为优先目标直至断线。
func (p *HubEndpointPool) MarkConnected(target string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.triedInRound = 0
	all := p.mergedLocked()
	for i, u := range all {
		if u == target {
			p.currentIndex = i
			return
		}
	}
}

// MarkFailure 记录一次建连失败或会话异常断开并轮转到下一个候选 Hub。
// 返回 fastRetry=true 表示本轮尚有未尝试的备用 Hub，调用方应短延迟（如 300ms）立即故障转移；
// 返回 fastRetry=false 表示本轮全部候选 Hub 均已尝试完毕，调用方应进入指数退避。
func (p *HubEndpointPool) MarkFailure() (fastRetry bool, nextTarget string, total int) {
	if p == nil {
		return false, "", 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	all := p.mergedLocked()
	total = len(all)
	if total <= 1 {
		p.triedInRound = 0
		if total == 1 {
			return false, all[0], 1
		}
		return false, "", 0
	}
	p.currentIndex = (p.currentIndex + 1) % total
	p.triedInRound++
	nextTarget = all[p.currentIndex]
	if p.triedInRound < total {
		return true, nextTarget, total
	}
	p.triedInRound = 0
	return false, nextTarget, total
}

// FormatFailoverWait 格式化多 Hub 重连日志提示。
func FormatFailoverWait(fastRetry bool, nextTarget string, total int, backoff time.Duration) string {
	if fastRetry && total > 1 {
		return fmt.Sprintf("300ms 后快速故障转移至备用 Hub %s（共 %d 个候选）", nextTarget, total)
	}
	if total > 1 {
		return fmt.Sprintf("%s 后继续轮询重连下一 Hub %s（共 %d 个候选）", backoff, nextTarget, total)
	}
	return fmt.Sprintf("%s 后自动重连", backoff)
}
