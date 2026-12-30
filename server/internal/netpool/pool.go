package netpool

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

const defaultFailureCooldown = 15 * time.Second

// PoolSnapshot 描述端点池当前的运行态观测摘要（供日志与控制台展示）。
type PoolSnapshot struct {
	Candidates  []string      `json:"candidates"`
	ActiveURL   string        `json:"active_url,omitempty"`
	LastLatency time.Duration `json:"last_latency_ns,omitempty"`
}

// EndpointPool 是线程安全的多地址端点池，统一封装：
// 1. 静态初始地址（configured）与动态发现地址（discovered）的合并去重；
// 2. 建连/重连时排除短期冷却地址后并发竞速择优（PickFastest）；
// 3. 断线/失败时记录冷却并给出是否应 300ms 快速切池（fastRetry）或整轮退避的决策。
type EndpointPool struct {
	mu              sync.Mutex
	mode            SchemeMode
	defaultPath     string
	probeTimeout    time.Duration
	failureCooldown time.Duration

	configured   []string
	discovered   []string
	lastSyncSig  string
	activeURL    string
	lastLatency  time.Duration
	currentIndex int
	triedInRound int
	cooldown     map[string]time.Time
}

// NewEndpointPool 基于初始配置字符串创建端点池（支持逗号分隔多地址）。
func NewEndpointPool(rawConfigured string, mode SchemeMode, defaultPath string) *EndpointPool {
	return &EndpointPool{
		mode:            mode,
		defaultPath:     defaultPath,
		probeTimeout:    defaultProbeTimeout,
		failureCooldown: defaultFailureCooldown,
		configured:      NormalizeURLs([]string{rawConfigured}, mode, defaultPath, false),
		cooldown:        make(map[string]time.Time),
	}
}

// SetProbeTimeout 允许测试或调用方按需覆盖并发探测超时。
func (p *EndpointPool) SetProbeTimeout(d time.Duration) {
	if p == nil || d <= 0 {
		return
	}
	p.mu.Lock()
	p.probeTimeout = d
	p.mu.Unlock()
}

// SetFailureCooldown 允许测试或调用方按需覆盖单地址失败冷却期。
func (p *EndpointPool) SetFailureCooldown(d time.Duration) {
	if p == nil || d <= 0 {
		return
	}
	p.mu.Lock()
	p.failureCooldown = d
	p.mu.Unlock()
}

// UpdateDiscovered 更新动态同步来的远端候选地址（自动过滤本机回环与容器别名）。
func (p *EndpointPool) UpdateDiscovered(rawPeers []string) (changed bool, total int) {
	if p == nil {
		return false, 0
	}
	next := NormalizeURLs(rawPeers, p.mode, p.defaultPath, true)
	sort.Strings(next)
	sig := strings.Join(next, ",")

	p.mu.Lock()
	defer p.mu.Unlock()
	if sig != p.lastSyncSig {
		p.discovered = next
		p.lastSyncSig = sig
		changed = true
	}
	return changed, len(p.mergedLocked())
}

// ReplaceConfigured 原地替换初始配置候选列表（用于网关地址列表变更时热更新而不重置冷却历史）。
func (p *EndpointPool) ReplaceConfigured(raws []string) {
	if p == nil {
		return
	}
	next := NormalizeURLs(raws, p.mode, p.defaultPath, false)
	p.mu.Lock()
	p.configured = next
	p.mu.Unlock()
}

// Candidates 返回合并后的全部去重候选地址。
func (p *EndpointPool) Candidates() []string {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mergedLocked()
}

// Snapshot 返回端点池当前候选地址、命中地址与延迟快照。
func (p *EndpointPool) Snapshot() PoolSnapshot {
	if p == nil {
		return PoolSnapshot{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return PoolSnapshot{
		Candidates:  p.mergedLocked(),
		ActiveURL:   p.activeURL,
		LastLatency: p.lastLatency,
	}
}

// NextTarget 返回当前游标指向的候选地址（不发起网络探测，供同步单元测试与回退使用）。
func (p *EndpointPool) NextTarget() string {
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

// PickFastest 优先对未处于失败冷却期的候选地址发起并发 TCP 竞速择优；
// 若全部候选都在冷却期或探测未命中，则自动放开冷却再尝试或回退到游标下一候选，保证始终能给出拨号目标。
func (p *EndpointPool) PickFastest(ctx context.Context) (target string, latency time.Duration) {
	if p == nil {
		return "", 0
	}
	p.mu.Lock()
	all := p.mergedLocked()
	timeout := p.probeTimeout
	now := time.Now()
	healthy := make([]string, 0, len(all))
	for _, ep := range all {
		if until, ok := p.cooldown[ep]; ok && now.Before(until) {
			continue
		}
		healthy = append(healthy, ep)
	}
	fallback := ""
	if len(all) > 0 {
		if p.currentIndex < 0 || p.currentIndex >= len(all) {
			p.currentIndex = 0
		}
		fallback = all[p.currentIndex]
	}
	p.mu.Unlock()

	if len(all) == 0 {
		return "", 0
	}
	if len(all) == 1 {
		return all[0], 0
	}

	probeList := healthy
	if len(probeList) == 0 {
		probeList = all
	}
	if len(probeList) == 1 {
		return probeList[0], 0
	}
	if win, rtt, ok := RaceFastest(ctx, probeList, timeout); ok {
		return win, rtt
	}
	// 若未冷却集合全不可达且仍有冷却中地址，放开全集最后再竞速一次（防止唯一可用节点刚过故障恢复）
	if len(healthy) > 0 && len(healthy) < len(all) {
		if win, rtt, ok := RaceFastest(ctx, all, timeout); ok {
			return win, rtt
		}
	}
	return fallback, 0
}

// MarkConnected 标记目标地址建连成功，清除其失败冷却并重置本轮故障切换计数。
func (p *EndpointPool) MarkConnected(target string, latency time.Duration) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.cooldown, target)
	p.activeURL = target
	p.lastLatency = latency
	p.triedInRound = 0
	all := p.mergedLocked()
	for i, ep := range all {
		if ep == target {
			p.currentIndex = i
			return
		}
	}
}

// MarkFailure 记录一次建连失败或断线，将该地址置入短期冷却并轮转到下一个候选地址。
// 返回 fastRetry=true 表示池内仍有未尝试的其他候选地址，调用方可短延迟（如 300ms）立即切池；
// 返回 fastRetry=false 表示一整轮候选均已尝试完毕，应进入指数退避。
func (p *EndpointPool) MarkFailure(failedTarget string) (fastRetry bool, nextTarget string, total int) {
	if p == nil {
		return false, "", 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if failedTarget != "" && p.failureCooldown > 0 {
		p.cooldown[failedTarget] = time.Now().Add(p.failureCooldown)
	}
	all := p.mergedLocked()
	total = len(all)
	if total <= 1 {
		p.triedInRound = 0
		if total == 1 {
			return false, all[0], 1
		}
		return false, "", 0
	}
	// 若当前游标恰好停在失败地址上则前移一位，否则也同步推进保证轮询覆盖全部地址
	for i, ep := range all {
		if ep == failedTarget {
			p.currentIndex = i
			break
		}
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

func (p *EndpointPool) mergedLocked() []string {
	return MergeEndpoints(p.configured, p.discovered)
}
