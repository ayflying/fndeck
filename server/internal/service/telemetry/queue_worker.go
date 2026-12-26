package telemetry

import (
	"context"
	"strings"
	"time"

	"github.com/gogf/gf/v2/frame/g"
)

const (
	// maxPendingLogQueue 有界日志队列容量上限，防极端 CC/突发流量撑爆内存。
	maxPendingLogQueue = 20000
	// defaultLogBatchSize 单次 HTTP 上报分片条数，避免单包过大打垮下游解析器。
	defaultLogBatchSize = 250
	// defaultMaxBatchesPerFlush 每个 3 秒刷写周期最多发出的批次数，实现匀速削峰填谷。
	defaultMaxBatchesPerFlush = 10
	// maxLogBackoff 下游持续不可用时的最大指数退避间隔。
	maxLogBackoff = 60 * time.Second
)

// QueueStatus 描述当前排队上报引擎的健康水位，供监控与边缘网关心跳上报。
type QueueStatus struct {
	PendingLogs         int    `json:"pending_logs"`
	DroppedLogsTotal    int64  `json:"dropped_logs_total"`
	ConsecutiveFailures int    `json:"consecutive_failures"`
	BackoffUntil        string `json:"backoff_until,omitempty"`
}

// EdgeLogItem 表示边缘网关批量压缩上报到 Hub 排队消费池的单条日志记录。
type EdgeLogItem struct {
	TsNano      int64   `json:"ts_nano"`
	UserID      int64   `json:"user_id,omitempty"`
	WorkspaceID int64   `json:"workspace_id,omitempty"`
	AppID       int64   `json:"app_id,omitempty"`
	Workspace   string  `json:"workspace,omitempty"`
	App         string  `json:"app,omitempty"`
	Category    string  `json:"category,omitempty"`
	Operation   string  `json:"operation,omitempty"`
	Target      string  `json:"target,omitempty"`
	Method      string  `json:"method,omitempty"`
	Path        string  `json:"path,omitempty"`
	Status      int     `json:"status,omitempty"`
	LatencyMs   float64 `json:"latency_ms,omitempty"`
	EgressBytes int64   `json:"egress_bytes,omitempty"`
	Body        string  `json:"body,omitempty"`
}

// EdgeMinuteBucket 表示边缘网关在本地预聚合后的单应用分钟级统计增量，大幅削减对 Hub 与 Redis 的写入压力。
type EdgeMinuteBucket struct {
	MinuteUnix int64     `json:"minute_unix"`
	Workspace  string    `json:"workspace"`
	App        string    `json:"app"`
	Requests   int64     `json:"requests"`
	Errors     int64     `json:"errors"`
	SumMs      float64   `json:"sum_ms"`
	Latencies  []float64 `json:"latencies,omitempty"`
}

// QueueStats 返回当前日志排队上报水位快照。
func (m *Manager) QueueStats() QueueStatus {
	return m.getLogQueue().Status()
}

// IngestEdgeLogs 接收边缘网关批量排队上报的日志并压入 Hub 有界排队池，匀速刷往 OTLP，
// 绝不直接在请求线程中同步转发下游，避免多台边缘网关并发冲垮可观测后端。
func (m *Manager) IngestEdgeLogs(items []EdgeLogItem) (accepted int, dropped int) {
	if len(items) == 0 {
		return 0, 0
	}
	m.mu.RLock()
	logEnabled := m.cfg.Enabled && m.cfg.EnableLogs
	m.mu.RUnlock()
	if !logEnabled {
		return 0, len(items)
	}

	nowNano := time.Now().UnixNano()
	q := m.getLogQueue()
	for _, it := range items {
		ts := it.TsNano
		if ts <= 0 {
			ts = nowNano
		}
		status := it.Status
		if status <= 0 {
			status = 200
		}
		target := truncateLogField(it.Target, 180)
		if target == "" {
			target = truncateLogField(it.Path, 180)
		}
		body := strings.TrimSpace(it.Body)
		if body == "" {
			body = truncateLogField(it.Method+" "+target, 256)
		}
		if q.Enqueue(pendingLog{
			tsNano:      ts,
			severity:    severityFromStatus(status),
			body:        truncateLogField(body, 256),
			userID:      it.UserID,
			workspaceID: it.WorkspaceID,
			appID:       it.AppID,
			app:         strings.TrimSpace(it.App),
			category:    normalizeCategory(it.Category, CategoryFn),
			operation:   strings.ToUpper(strings.TrimSpace(it.Operation)),
			target:      target,
			method:      strings.ToUpper(strings.TrimSpace(it.Method)),
			path:        truncateLogField(it.Path, 180),
			status:      status,
			latencyMs:   round1(it.LatencyMs),
			egressBytes: maxInt64Zero(it.EgressBytes),
		}) {
			dropped++
		} else {
			accepted++
		}
	}
	return accepted, dropped
}

// IngestEdgeMinuteStats 合并边缘网关预聚合后的分钟级流量统计，更新本地滑动窗口并排队批量写入共享 Redis。
func (m *Manager) IngestEdgeMinuteStats(buckets []EdgeMinuteBucket) {
	if len(buckets) == 0 {
		return
	}
	m.mu.Lock()
	for _, item := range buckets {
		if item.Requests <= 0 {
			continue
		}
		minUnix := item.MinuteUnix
		if minUnix <= 0 {
			minUnix = time.Now().Truncate(time.Minute).Unix()
		}
		m.recordMinuteBucketLocked(minUnix, item.Workspace, item.App, item.Requests, item.Errors, item.SumMs, item.Latencies)
	}
	m.mu.Unlock()
}

// flushLogsStep 按有界分片与限速上限从队列匀速取出并上报日志；失败时自动回放队列头部并触发指数退避。
func (m *Manager) flushLogsStep(ctx context.Context, forceAll bool) {
	m.mu.RLock()
	cfg := m.cfg
	m.mu.RUnlock()

	q := m.getLogQueue()
	if !cfg.Enabled {
		q.Clear()
		return
	}
	if !cfg.EnableLogs {
		return
	}

	taken, dropped := q.Take(defaultLogBatchSize*defaultMaxBatchesPerFlush, forceAll)
	if dropped > 0 {
		g.Log().Warningf(ctx, "OTLP 日志队列达到容量上限（%d），本周期采样丢弃 %d 条低优先级事件以保护主业务", maxPendingLogQueue, dropped)
	}
	if len(taken) == 0 {
		return
	}
	logsURL, _ := resolveOTLPEndpoints(cfg)
	if logsURL == "" {
		return
	}

	for offset := 0; offset < len(taken); offset += defaultLogBatchSize {
		end := offset + defaultLogBatchSize
		if end > len(taken) {
			end = len(taken)
		}
		chunk := taken[offset:end]
		if _, err := m.pushOTLPLogs(ctx, cfg, logsURL, chunk); err != nil {
			g.Log().Warningf(ctx, "OTLP 日志排队分片上报失败（chunk=%d, url=%s），已自动回放排队并触发退避: %v", len(chunk), logsURL, err)
			q.RequeueWithBackoff(taken[offset:])
			return
		}
	}
	q.MarkSuccess()
}

// flushMetricsStep 上报当前累计的增量指标计数（与日志队列解耦）。
func (m *Manager) flushMetricsStep(ctx context.Context) {
	m.mu.Lock()
	cfg := m.cfg
	if !cfg.Enabled || !cfg.EnableMetrics {
		m.mu.Unlock()
		return
	}
	deltaReq := m.totalReq - m.lastFlushReq
	deltaErr := m.totalErr - m.lastFlushErr
	m.lastFlushReq = m.totalReq
	m.lastFlushErr = m.totalErr
	m.mu.Unlock()

	_, metricsURL := resolveOTLPEndpoints(cfg)
	if metricsURL != "" && (deltaReq > 0 || deltaErr > 0) {
		if _, err := m.pushOTLPMetrics(ctx, cfg, metricsURL, deltaReq, deltaErr); err != nil {
			g.Log().Warningf(ctx, "OTLP 指标批量上报失败（url=%s）: %v", metricsURL, err)
		}
	}
}
