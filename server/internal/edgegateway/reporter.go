package edgegateway

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	edgeMaxLogQueue        = 20000
	edgeLogBatchSize       = 250
	edgeMaxBatchesPerFlush = 8
	edgeMaxReportBackoff   = 60 * time.Second

	// 降频合批周期：访问日志 10s 匀速合批（队列触达单批 250 条立即唤醒不积压）；
	// 计费与分钟级指标 20s 预聚合上报，显著降低跨机小包频次，空闲 0 流量。
	edgeBanFlushInterval   = 1 * time.Second
	edgeLogFlushInterval   = 10 * time.Second
	edgeUsageFlushInterval = 20 * time.Second
)

// ReporterSink 定义边缘排队引擎向 Hub 发送批量日志、预聚合用量与去重封禁名单的抽象接口。
type ReporterSink interface {
	SendBans(ctx context.Context, bans []secguard.BanSyncEntry) error
	SendLogs(ctx context.Context, logs []telemetry.EdgeLogItem) error
	SendUsage(ctx context.Context, payload tunnel.GatewayReportUsagePayload) error
}

// Reporter 实现边缘网关侧的三条独立排队削峰上报通道：
// 1. CC 清洗封禁 IP 去重排队（1 秒合批上报 Hub 触发全网联防）；
// 2. 访问日志有界排队（直接复用 telemetry.PriorityQueue，满载保 4xx/5xx、分片匀速上报、失败指数退避）；
// 3. 分钟级指标与计费增量预聚合排队（每 5 秒打包低频上报，失败本地合并重试，精确不丢账）。
type Reporter struct {
	gatewayUID string
	sink       ReporterSink

	banMu      sync.Mutex
	pendingBan map[string]secguard.BanSyncEntry

	logQueue  *telemetry.PriorityQueue[telemetry.EdgeLogItem]
	logWakeCh chan struct{}

	usageMu        sync.Mutex
	pendingMinutes map[string]*telemetry.EdgeMinuteBucket
	pendingUsage   map[int64]*tunnel.EdgeUsageDelta
}

// NewReporter 创建边缘网关排队削峰上报器。
func NewReporter(gatewayUID string, sink ReporterSink) *Reporter {
	return &Reporter{
		gatewayUID: strings.TrimSpace(gatewayUID),
		sink:       sink,
		pendingBan: make(map[string]secguard.BanSyncEntry),
		logQueue: telemetry.NewPriorityQueue(
			edgeMaxLogQueue,
			edgeMaxReportBackoff,
			func(it telemetry.EdgeLogItem) bool { return it.Status >= 400 },
			func(it telemetry.EdgeLogItem) bool { return it.Status > 0 && it.Status < 400 },
		),
		logWakeCh:      make(chan struct{}, 1),
		pendingMinutes: make(map[string]*telemetry.EdgeMinuteBucket),
		pendingUsage:   make(map[int64]*tunnel.EdgeUsageDelta),
	}
}

// EnqueueBan 将边缘刚清洗封禁的恶意 IP 按 IP 去重压入上报队列。
func (r *Reporter) EnqueueBan(entry secguard.BanSyncEntry) {
	ip := strings.TrimSpace(entry.IP)
	if ip == "" {
		return
	}
	if entry.SourceGateway == "" {
		entry.SourceGateway = r.gatewayUID
	}
	r.banMu.Lock()
	r.pendingBan[ip] = entry
	r.banMu.Unlock()
}

// EnqueueLog 将单条请求日志非阻塞压入有界优先级队列（满载优先保留 4xx/5xx 异常日志）；
// 当积压达到整批上限（250 条）时主动唤醒立即冲刷，低频时段按 10s 周期攒批发送节省跨机流量。
func (r *Reporter) EnqueueLog(item telemetry.EdgeLogItem) {
	r.logQueue.Enqueue(item)
	if r.logWakeCh != nil && r.logQueue.Status().PendingLogs >= edgeLogBatchSize {
		select {
		case r.logWakeCh <- struct{}{}:
		default:
		}
	}
}

// RecordRequest 将单次请求同时记入本地分钟指标预聚合桶、计费增量桶与异步日志队列（微秒级无网络 I/O）。
func (r *Reporter) RecordRequest(route *tunnel.EdgeAppRoute, category, method, reqPath string, status int, latencyMs float64, egressBytes int64, activeSec float64) {
	if route == nil {
		return
	}
	now := time.Now()
	minUnix := now.Truncate(time.Minute).Unix()
	var errDelta int64
	if status >= 400 {
		errDelta = 1
	}

	r.usageMu.Lock()
	mKey := fmt.Sprintf("%d:%s/%s", minUnix, route.WorkspaceSlug, route.AppSlug)
	mb, ok := r.pendingMinutes[mKey]
	if !ok {
		mb = &telemetry.EdgeMinuteBucket{
			MinuteUnix: minUnix,
			Workspace:  route.WorkspaceSlug,
			App:        route.AppSlug,
		}
		r.pendingMinutes[mKey] = mb
	}
	mb.Requests++
	mb.Errors += errDelta
	mb.SumMs += latencyMs
	if len(mb.Latencies) < 64 {
		mb.Latencies = append(mb.Latencies, latencyMs)
	}

	ud, ok := r.pendingUsage[route.AppID]
	if !ok {
		ud = &tunnel.EdgeUsageDelta{
			AppID:       route.AppID,
			WorkspaceID: route.WorkspaceID,
			OwnerUserID: route.OwnerUserID,
			PoolID:      route.PoolID,
		}
		r.pendingUsage[route.AppID] = ud
	}
	if category == telemetry.CategoryStatic {
		ud.StaticRequests++
		if egressBytes > 0 {
			ud.StaticEgress += egressBytes
		}
	} else {
		ud.FnInvocations++
		if egressBytes > 0 {
			ud.FnEgressBytes += egressBytes
		}
		if activeSec > 0 {
			if route.CPUCores > 0 {
				ud.FnVCPUSec += activeSec * route.CPUCores
			}
			if route.MemoryMB > 0 {
				ud.FnGBs += activeSec * (float64(route.MemoryMB) / 1024.0)
			}
		}
	}
	r.usageMu.Unlock()

	r.EnqueueLog(telemetry.EdgeLogItem{
		TsNano:      now.UnixNano(),
		UserID:      route.OwnerUserID,
		WorkspaceID: route.WorkspaceID,
		AppID:       route.AppID,
		Workspace:   route.WorkspaceSlug,
		App:         route.AppSlug,
		Category:    category,
		Operation:   strings.ToUpper(strings.TrimSpace(method)),
		Target:      reqPath,
		Method:      strings.ToUpper(strings.TrimSpace(method)),
		Path:        reqPath,
		Status:      status,
		LatencyMs:   latencyMs,
		EgressBytes: egressBytes,
		Body:        fmt.Sprintf("%s %s -> %d (%.1fms, %dB)", method, reqPath, status, latencyMs, egressBytes),
	})
}

// Stats 返回当前排队积压与累计丢弃条数，供网关心跳上报与观测。
func (r *Reporter) Stats() (pendingLogs int, droppedLogs int64) {
	st := r.logQueue.Status()
	return st.PendingLogs, st.DroppedLogsTotal
}

// Run 启动三条独立定时排空协程，直至 ctx 取消并尽力做最后一次收尾刷写。
func (r *Reporter) Run(ctx context.Context) {
	banTicker := time.NewTicker(edgeBanFlushInterval)
	logTicker := time.NewTicker(edgeLogFlushInterval)
	usageTicker := time.NewTicker(edgeUsageFlushInterval)
	defer banTicker.Stop()
	defer logTicker.Stop()
	defer usageTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			flushCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			r.FlushBansOnce(flushCtx)
			r.FlushUsageOnce(flushCtx)
			r.FlushLogsOnce(flushCtx, true)
			cancel()
			return
		case <-banTicker.C:
			r.FlushBansOnce(ctx)
		case <-logTicker.C:
			r.FlushLogsOnce(ctx, false)
		case <-r.logWakeCh:
			r.FlushLogsOnce(ctx, false)
		case <-usageTicker.C:
			r.FlushUsageOnce(ctx)
		}
	}
}

// FlushBansOnce 将去重后的新清洗恶意 IP 一次性上报给 Hub；失败则放回待下一秒重试。
func (r *Reporter) FlushBansOnce(ctx context.Context) {
	if r.sink == nil {
		return
	}
	r.banMu.Lock()
	if len(r.pendingBan) == 0 {
		r.banMu.Unlock()
		return
	}
	batch := make([]secguard.BanSyncEntry, 0, len(r.pendingBan))
	for _, b := range r.pendingBan {
		batch = append(batch, b)
	}
	r.pendingBan = make(map[string]secguard.BanSyncEntry)
	r.banMu.Unlock()

	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err := r.sink.SendBans(callCtx, batch)
	cancel()
	if err != nil {
		r.banMu.Lock()
		for _, b := range batch {
			if _, exists := r.pendingBan[b.IP]; !exists {
				r.pendingBan[b.IP] = b
			}
		}
		r.banMu.Unlock()
	}
}

// FlushLogsOnce 按分片与速率上限匀速上报日志；失败自动回放头部并指数退避。
func (r *Reporter) FlushLogsOnce(ctx context.Context, forceAll bool) {
	if r.sink == nil {
		return
	}
	taken, _ := r.logQueue.Take(edgeLogBatchSize*edgeMaxBatchesPerFlush, forceAll)
	if len(taken) == 0 {
		return
	}
	for offset := 0; offset < len(taken); offset += edgeLogBatchSize {
		end := offset + edgeLogBatchSize
		if end > len(taken) {
			end = len(taken)
		}
		callCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		err := r.sink.SendLogs(callCtx, taken[offset:end])
		cancel()
		if err != nil {
			r.logQueue.RequeueWithBackoff(taken[offset:])
			return
		}
	}
	r.logQueue.MarkSuccess()
}

// FlushUsageOnce 打包上报预聚合的分钟统计与计费增量；若 Hub 短暂不可达则无缝合回本地缓冲，绝不丢账。
func (r *Reporter) FlushUsageOnce(ctx context.Context) {
	if r.sink == nil {
		return
	}
	r.usageMu.Lock()
	if len(r.pendingMinutes) == 0 && len(r.pendingUsage) == 0 {
		r.usageMu.Unlock()
		return
	}
	payload := tunnel.GatewayReportUsagePayload{
		Minutes: make([]telemetry.EdgeMinuteBucket, 0, len(r.pendingMinutes)),
		Usage:   make([]tunnel.EdgeUsageDelta, 0, len(r.pendingUsage)),
	}
	for _, m := range r.pendingMinutes {
		payload.Minutes = append(payload.Minutes, *m)
	}
	for _, u := range r.pendingUsage {
		payload.Usage = append(payload.Usage, *u)
	}
	r.pendingMinutes = make(map[string]*telemetry.EdgeMinuteBucket)
	r.pendingUsage = make(map[int64]*tunnel.EdgeUsageDelta)
	r.usageMu.Unlock()

	callCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	err := r.sink.SendUsage(callCtx, payload)
	cancel()
	if err != nil {
		r.usageMu.Lock()
		for _, m := range payload.Minutes {
			key := fmt.Sprintf("%d:%s/%s", m.MinuteUnix, m.Workspace, m.App)
			if cur, ok := r.pendingMinutes[key]; ok {
				cur.Requests += m.Requests
				cur.Errors += m.Errors
				cur.SumMs += m.SumMs
			} else {
				cp := m
				r.pendingMinutes[key] = &cp
			}
		}
		for _, u := range payload.Usage {
			if cur, ok := r.pendingUsage[u.AppID]; ok {
				cur.FnInvocations += u.FnInvocations
				cur.FnVCPUSec += u.FnVCPUSec
				cur.FnGBs += u.FnGBs
				cur.FnEgressBytes += u.FnEgressBytes
				cur.StaticRequests += u.StaticRequests
				cur.StaticEgress += u.StaticEgress
			} else {
				cp := u
				r.pendingUsage[u.AppID] = &cp
			}
		}
		r.usageMu.Unlock()
	}
}
