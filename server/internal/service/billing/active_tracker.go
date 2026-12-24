package billing

import (
	"context"
	"sync"
	"time"
)

// activeAppWindow 记录单个应用在本 Hub 实例上的并发活跃窗口状态。
// 设计目标：
//  1. 同应用并发去重：无论同一容器当前并发处理 1 条还是 N 条 HTTP/WebSocket 请求，
//     只按容器实际活跃时长（并集）× 有效活跃副本数 × 实例内存计算 GBs，避免长连接或并发请求翻倍扣费；
//  2. 剔除冷启动等待：调用方在容器就绪后才调用 BeginAppActive，不包含休眠唤醒等待时长；
//  3. 长连接实时切片：后台定时触发 FlushActiveApps，按时间片实时入账并精准拆分跨整点小时边界。
type activeAppWindow struct {
	meta        *AppOwnerMeta
	inflight    int64
	activeSince time.Time
	replicas    int // 上报的运行副本数（至少按 1 计）
}

// activeTracker 维护进程内各应用的并发活跃窗口，线程安全，支持注入时钟供单测精确验证。
type activeTracker struct {
	mu      sync.Mutex
	apps    map[int64]*activeAppWindow
	nowFunc func() time.Time
}

func newActiveTracker() *activeTracker {
	return &activeTracker{
		apps:    make(map[int64]*activeAppWindow),
		nowFunc: time.Now,
	}
}

func (t *activeTracker) now() time.Time {
	if t != nil && t.nowFunc != nil {
		return t.nowFunc()
	}
	return time.Now()
}

// effectiveReplicas 计算当前时刻应计费的有效活跃副本数：
// 至少为 1，且不超过当前在途请求数 inflight，避免弹性缩容残留副本期间多计费。
func effectiveReplicas(reportedReplicas int, inflight int64) int {
	if inflight <= 0 {
		return 0
	}
	r := reportedReplicas
	if r < 1 {
		r = 1
	}
	if int64(r) > inflight {
		r = int(inflight)
	}
	return r
}

// BeginAppActive 登记应用进入一次活跃执行会话（应在容器就绪/冷启动完成后调用），
// 返回幂等的结束回调；当最后一个并发请求退出时结算本段活跃窗口 GBs。
func (m *Meter) BeginAppActive(meta *AppOwnerMeta, reportedReplicas int) func(ctx context.Context) {
	if m == nil || meta == nil || meta.AppID <= 0 || meta.OwnerUserID <= 0 {
		return func(context.Context) {}
	}
	if m.active == nil {
		m.active = newActiveTracker()
	}

	// 在进入并发前，若已有活跃窗口且副本数/并发导致有效副本数发生变化，先结算变更前片段再切状态
	now := m.active.now()
	var preSpans []activeSpan

	m.active.mu.Lock()
	st, ok := m.active.apps[meta.AppID]
	if !ok {
		st = &activeAppWindow{
			meta:        cloneMeta(meta),
			inflight:    1,
			activeSince: now,
			replicas:    normalizeReplicas(reportedReplicas),
		}
		m.active.apps[meta.AppID] = st
	} else {
		oldEff := effectiveReplicas(st.replicas, st.inflight)
		newReplicas := normalizeReplicas(reportedReplicas)
		newEff := effectiveReplicas(newReplicas, st.inflight+1)
		if oldEff != newEff && now.After(st.activeSince) {
			preSpans = splitSpanByHour(st.meta, st.activeSince, now, oldEff)
			st.activeSince = now
		}
		st.meta = cloneMeta(meta)
		st.replicas = newReplicas
		st.inflight++
	}
	m.active.mu.Unlock()

	m.commitActiveSpans(context.Background(), preSpans)

	var once sync.Once
	return func(ctx context.Context) {
		once.Do(func() {
			m.endAppActive(ctx, meta.AppID)
		})
	}
}

func (m *Meter) endAppActive(ctx context.Context, appID int64) {
	if m == nil || m.active == nil || appID <= 0 {
		return
	}
	now := m.active.now()
	var spans []activeSpan

	m.active.mu.Lock()
	st, ok := m.active.apps[appID]
	if ok && st.inflight > 0 {
		oldEff := effectiveReplicas(st.replicas, st.inflight)
		nextInflight := st.inflight - 1
		if nextInflight <= 0 {
			// 最后一个在途请求结束：结算整段活跃窗口（极短请求按最低 1ms 起算）
			endAt := now
			if endAt.Sub(st.activeSince) < time.Millisecond {
				endAt = st.activeSince.Add(time.Millisecond)
			}
			spans = splitSpanByHour(st.meta, st.activeSince, endAt, oldEff)
			delete(m.active.apps, appID)
		} else {
			newEff := effectiveReplicas(st.replicas, nextInflight)
			if oldEff != newEff && now.After(st.activeSince) {
				spans = splitSpanByHour(st.meta, st.activeSince, now, oldEff)
				st.activeSince = now
			}
			st.inflight = nextInflight
		}
	}
	m.active.mu.Unlock()

	m.commitActiveSpans(ctx, spans)
}

// FlushActiveApps 将当前仍在运行中的活跃应用（典型场景：WebSocket / SSE 长连接）
// 截至当前时刻的活跃 GBs 切片写入计费桶，并推进游标，确保仪表盘实时可见且小时账单精准分割。
func (m *Meter) FlushActiveApps(ctx context.Context) {
	if m == nil || m.active == nil {
		return
	}
	now := m.active.now()
	var spans []activeSpan

	m.active.mu.Lock()
	for _, st := range m.active.apps {
		if st.inflight <= 0 || !now.After(st.activeSince) {
			continue
		}
		eff := effectiveReplicas(st.replicas, st.inflight)
		spans = append(spans, splitSpanByHour(st.meta, st.activeSince, now, eff)...)
		st.activeSince = now
	}
	m.active.mu.Unlock()

	m.commitActiveSpans(ctx, spans)
}

type activeSpan struct {
	meta     *AppOwnerMeta
	bucketAt time.Time
	vcpuSec  float64
	gbs      float64
}

// splitSpanByHour 将跨越整点小时边界的活跃区间按整点切片，确保每小时账单精确归属对应 hour_bucket。
// 同时按“有效活跃副本数 × CPU 核数 × 活跃秒数”与“有效活跃副本数 × 内存 GB × 活跃秒数”输出双维度算力。
func splitSpanByHour(meta *AppOwnerMeta, from, to time.Time, replicas int) []activeSpan {
	if meta == nil || replicas <= 0 || !to.After(from) {
		return nil
	}
	memGB := float64(meta.MemoryMB) / 1024.0
	if memGB <= 0 {
		memGB = 256.0 / 1024.0
	}
	cpuCores := meta.CPUCores
	if cpuCores <= 0 {
		cpuCores = 0.5
	}
	var out []activeSpan
	cur := from
	for cur.Before(to) {
		nextHour := cur.Truncate(time.Hour).Add(time.Hour)
		segEnd := to
		if nextHour.Before(segEnd) {
			segEnd = nextHour
		}
		durSec := segEnd.Sub(cur).Seconds()
		if durSec > 0 {
			out = append(out, activeSpan{
				meta:     meta,
				bucketAt: cur,
				vcpuSec:  float64(replicas) * cpuCores * durSec,
				gbs:      float64(replicas) * memGB * durSec,
			})
		}
		cur = segEnd
	}
	return out
}

func (m *Meter) commitActiveSpans(ctx context.Context, spans []activeSpan) {
	if len(spans) == 0 {
		return
	}
	if !CurrentConfig().Enabled && !CurrentAntiAbuseConfig().Enabled {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for _, sp := range spans {
		if (sp.gbs <= 0 && sp.vcpuSec <= 0) || sp.meta == nil {
			continue
		}
		m.recordDelta(ctx, sp.bucketAt, sp.meta, UsageMetrics{
			FnVCPUSec: sp.vcpuSec,
			FnGBs:     sp.gbs,
		})
	}
}

func normalizeReplicas(r int) int {
	if r < 1 {
		return 1
	}
	return r
}

func cloneMeta(in *AppOwnerMeta) *AppOwnerMeta {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}
