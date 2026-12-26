package telemetry

import (
	"sync"
	"time"
)

const (
	// priorityScanWindow 队列满载时仅扫描前 256 条寻找低优先级条目替换，防止极端高并发下 O(N) 锁争用。
	priorityScanWindow = 256
)

// PriorityQueue 是并发安全的泛型有界优先级排队与退避缓冲引擎（Hub OTLP 上报与纯边缘网关削峰上报共用）：
//   - 容量严格有界（maxCap），防止极端 CC 洪峰或下游宕机撑爆内存；
//   - 满载时优先保住高优先级元素（如 4xx/5xx 异常日志），仅在有界窗口内淘汰旧的普通元素；
//   - 支持按单次上限匀速分片出队、失败头部回放与指数退避（2s → 4s → ... → maxBackoff），彻底防止打垮下游。
type PriorityQueue[T any] struct {
	mu                  sync.Mutex
	items               []T
	maxCap              int
	maxBackoff          time.Duration
	isHighPriority      func(T) bool
	isLowPriority       func(T) bool
	droppedSinceDrain   int64
	droppedTotal        int64
	consecutiveFailures int
	backoffUntil        time.Time
}

// NewPriorityQueue 创建有界优先级排队缓冲器。
// isHighPriority 判定高优先级条目（如状态码 >= 400），isLowPriority 判定满载时可被挤出的普通条目（如 1..399）。
func NewPriorityQueue[T any](maxCap int, maxBackoff time.Duration, isHighPriority, isLowPriority func(T) bool) *PriorityQueue[T] {
	if maxCap <= 0 {
		maxCap = maxPendingLogQueue
	}
	if maxBackoff <= 0 {
		maxBackoff = maxLogBackoff
	}
	return &PriorityQueue[T]{
		maxCap:         maxCap,
		maxBackoff:     maxBackoff,
		isHighPriority: isHighPriority,
		isLowPriority:  isLowPriority,
	}
}

// Enqueue 非阻塞写入单条记录；若达到容量上限则按优先级策略淘汰并累计丢弃计数，返回是否发生丢弃。
func (q *PriorityQueue[T]) Enqueue(item T) (dropped bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) < q.maxCap {
		q.items = append(q.items, item)
		return false
	}
	q.droppedSinceDrain++
	q.droppedTotal++
	if q.isHighPriority != nil && q.isLowPriority != nil && q.isHighPriority(item) {
		limit := len(q.items)
		if limit > priorityScanWindow {
			limit = priorityScanWindow
		}
		for i := 0; i < limit; i++ {
			if q.isLowPriority(q.items[i]) {
				q.items[i] = item
				return true
			}
		}
	}
	return true
}

// Take 按 maxTake 上限从队头匀速取出一批待上报条目；若当前仍处于指数退避期且 forceAll=false 则返回 nil。
// 同时返回自上次调用以来新增的采样丢弃条数，便于周期汇总打告警日志。
func (q *PriorityQueue[T]) Take(maxTake int, forceAll bool) (taken []T, droppedDelta int64) {
	now := time.Now()
	q.mu.Lock()
	defer q.mu.Unlock()

	if !forceAll && !q.backoffUntil.IsZero() && now.Before(q.backoffUntil) {
		return nil, 0
	}
	droppedDelta = q.droppedSinceDrain
	q.droppedSinceDrain = 0
	if len(q.items) == 0 {
		return nil, droppedDelta
	}

	take := maxTake
	if forceAll || take <= 0 || take > len(q.items) {
		take = len(q.items)
	}
	taken = make([]T, take)
	copy(taken, q.items[:take])

	rem := q.items[take:]
	if len(rem) == 0 {
		q.items = nil
	} else {
		// 显式拷贝剩余切片释放旧底层数组，避免大流量高峰后常驻超大 backing array 泄漏内存。
		next := make([]T, len(rem))
		copy(next, rem)
		q.items = next
	}
	return taken, droppedDelta
}

// RequeueWithBackoff 将上报失败的分片回放至队列头部并计算下一次指数退避时间（上限 maxBackoff）。
func (q *PriorityQueue[T]) RequeueWithBackoff(failed []T) {
	if len(failed) == 0 {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()

	q.consecutiveFailures++
	shift := q.consecutiveFailures - 1
	if shift > 5 {
		shift = 5
	}
	backoff := time.Duration(2<<shift) * time.Second
	if backoff > q.maxBackoff {
		backoff = q.maxBackoff
	}
	q.backoffUntil = time.Now().Add(backoff)

	combined := make([]T, 0, len(failed)+len(q.items))
	combined = append(combined, failed...)
	combined = append(combined, q.items...)
	if len(combined) > q.maxCap {
		overflow := int64(len(combined) - q.maxCap)
		q.droppedSinceDrain += overflow
		q.droppedTotal += overflow
		combined = combined[:q.maxCap]
	}
	q.items = combined
}

// MarkSuccess 在一整轮分片全部发送成功后清零连续失败计数与退避时间窗。
func (q *PriorityQueue[T]) MarkSuccess() {
	q.mu.Lock()
	q.consecutiveFailures = 0
	q.backoffUntil = time.Time{}
	q.mu.Unlock()
}

// Clear 清空当前队列与退避状态（用于关闭 OTLP 上报开关时释放缓冲）。
func (q *PriorityQueue[T]) Clear() {
	q.mu.Lock()
	q.items = nil
	q.droppedSinceDrain = 0
	q.consecutiveFailures = 0
	q.backoffUntil = time.Time{}
	q.mu.Unlock()
}

// Status 返回当前队列水位、累计丢弃数、连续失败次数与退避截止时间。
func (q *PriorityQueue[T]) Status() QueueStatus {
	q.mu.Lock()
	defer q.mu.Unlock()
	st := QueueStatus{
		PendingLogs:         len(q.items),
		DroppedLogsTotal:    q.droppedTotal,
		ConsecutiveFailures: q.consecutiveFailures,
	}
	if !q.backoffUntil.IsZero() && time.Now().Before(q.backoffUntil) {
		st.BackoffUntil = q.backoffUntil.Format(time.RFC3339)
	}
	return st
}
