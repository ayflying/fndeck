package tunnel

import (
	"context"
	"fmt"
	"time"

	"github.com/ayflying/fndeck/server/internal/netpool"
)

// HubEndpointPool 复用公共 netpool.EndpointPool，为 Agent 与边缘网关提供多 Hub 候选池、
// 并发测速择优（PickFastest）与 300ms 快速故障转移能力。
type HubEndpointPool struct {
	inner *netpool.EndpointPool
}

// NewHubEndpointPool 解析初始 Hub 地址串并构建多 Hub 故障转移端点池。
func NewHubEndpointPool(rawURLs, defaultPath string) *HubEndpointPool {
	return &HubEndpointPool{
		inner: netpool.NewEndpointPool(rawURLs, netpool.SchemeWS, defaultPath),
	}
}

// ParseHubWSURLs 解析逗号或空白分隔的一个或多个 Hub 地址，统一规范化为 ws:// 或 wss:// 完整隧道地址。
func ParseHubWSURLs(raw, defaultPath string) []string {
	return netpool.NormalizeURLs([]string{raw}, netpool.SchemeWS, defaultPath, false)
}

// DerivePeerWSURL 将集群内 Hub 登记的 HTTP PeerURL（如 http://10.7.204.166:18001）
// 转换为跨机可达的 WebSocket 隧道地址；过滤仅容器内或本机回环有效的地址，防止污染跨机节点。
func DerivePeerWSURL(peerHTTPURL, defaultPath string) string {
	return netpool.NormalizeURL(peerHTTPURL, netpool.SchemeWS, defaultPath, true)
}

// UpdateDiscovered 更新从 Hub 心跳回执同步来的集群在线 Hub 列表；返回是否有变化及当前候选总数。
func (p *HubEndpointPool) UpdateDiscovered(peerHTTPURLs []string) (changed bool, total int) {
	if p == nil || p.inner == nil {
		return false, 0
	}
	return p.inner.UpdateDiscovered(peerHTTPURLs)
}

// Candidates 返回合并初始配置与动态发现后的去重有序 Hub 隧道地址列表。
func (p *HubEndpointPool) Candidates() []string {
	if p == nil || p.inner == nil {
		return nil
	}
	return p.inner.Candidates()
}

// NextTarget 返回当前游标指向的候选 Hub 地址（不触发网络探测）。
func (p *HubEndpointPool) NextTarget() string {
	if p == nil || p.inner == nil {
		return ""
	}
	return p.inner.NextTarget()
}

// PickFastest 并发探测当前非冷却候选 Hub 池，返回最快可达的目标地址与探测延迟。
func (p *HubEndpointPool) PickFastest(ctx context.Context) (string, time.Duration) {
	if p == nil || p.inner == nil {
		return "", 0
	}
	return p.inner.PickFastest(ctx)
}

// MarkConnected 在某个 Hub 成功建立会话后清除其冷却并重置本轮故障切换计数。
func (p *HubEndpointPool) MarkConnected(target string, latency ...time.Duration) {
	if p == nil || p.inner == nil {
		return
	}
	var rtt time.Duration
	if len(latency) > 0 {
		rtt = latency[0]
	}
	p.inner.MarkConnected(target, rtt)
}

// MarkFailure 记录一次建连失败或会话异常断开，冷却刚失效的目标并轮转到下一个候选 Hub。
func (p *HubEndpointPool) MarkFailure(failedTarget ...string) (fastRetry bool, nextTarget string, total int) {
	if p == nil || p.inner == nil {
		return false, "", 0
	}
	target := ""
	if len(failedTarget) > 0 {
		target = failedTarget[0]
	}
	return p.inner.MarkFailure(target)
}

// FormatFailoverWait 格式化多路径故障转移重连日志提示（供 Hub 与边缘网关共用）。
func FormatFailoverWait(fastRetry bool, nextTarget string, total int, backoff time.Duration) string {
	if fastRetry && total > 1 {
		return fmt.Sprintf("300ms 后快速故障转移至备用入口 %s（共 %d 个候选）", nextTarget, total)
	}
	if total > 1 {
		return fmt.Sprintf("%s 后继续轮询重连下一入口 %s（共 %d 个候选）", backoff, nextTarget, total)
	}
	return fmt.Sprintf("%s 后自动重连", backoff)
}
