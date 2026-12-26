// Package telemetry 提供网关实时指标环形统计窗口（支撑仪表盘趋势图）与标准 OTLP/HTTP 日志/指标排队热导出能力。
// 按职责拆分为四个聚焦文件：
// - telemetry.go：核心配置、60 分钟滑动窗口、统一快照构建与后台刷写循环；
// - priority_queue.go：Hub 与纯边缘网关共用的泛型有界优先级排队与退避引擎；
// - queue_worker.go：日志分片匀速上报、边缘批数据摄入与指标刷写；
// - otlp_export.go：OTLP/HTTP 协议封装与自动 gzip 压缩推送；
// - redis_agg.go：多副本共享 Redis 分钟级预聚合批量刷写与聚合查询。
package telemetry

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
)

// 扣费与访问日志分类常量，与计费核心维度一一对应。
const (
	CategoryFn      = "fn"      // 云函数泛域名调用
	CategoryCron    = "cron"    // 定时任务触发云函数
	CategoryStatic  = "static"  // 前端静态网页托管
	CategoryData    = "data"    // 内置数据库 SQL / KV / 集合读写
	CategoryStorage = "storage" // 内置云存储上传 / 下载

	gzipMinBodyBytes = 1024 // 超过 1KB 自动启用 gzip 压缩，降低 OTLP 出口带宽与下游解析压力
)

// OTLPConfig 定义系统管理中可动态热更新的 OTLP 可观测性配置。
type OTLPConfig struct {
	Enabled            bool              `json:"enabled"`
	EnableLogs         bool              `json:"enable_logs"`
	EnableMetrics      bool              `json:"enable_metrics"`
	Protocol           string            `json:"protocol"`             // http（推荐，兼容 OTLP/HTTP 接收端）
	Endpoint           string            `json:"endpoint"`             // 基础地址，如 http://openobserve:5080/api/default
	LogsEndpoint       string            `json:"logs_endpoint"`        // 可选独立日志上报完整 URL
	MetricsEndpoint    string            `json:"metrics_endpoint"`     // 可选独立指标上报完整 URL
	ServiceName        string            `json:"service_name"`         // 默认 fndeck
	StreamName         string            `json:"stream_name"`          // 可选独立日志流名，对应 stream-name 请求头
	MetricsIntervalSec int               `json:"metrics_interval_sec"` // 默认 15 秒
	Headers            map[string]string `json:"headers"`              // 含 Authorization、organization 等（密文落盘）
	ExternalURLTpl     string            `json:"external_url_tpl"`     // 可选外部可观测平台跳转模板
}

// SeriesPoint 表示仪表盘时间序列中的单分钟统计点。
type SeriesPoint struct {
	Time     string  `json:"time"`
	Requests int64   `json:"requests"`
	Errors   int64   `json:"errors"`
	P95Ms    float64 `json:"p95_ms"`
}

// AppTrafficStat 表示单个应用在近 1 小时内的流量汇总。
type AppTrafficStat struct {
	Workspace string  `json:"workspace"`
	App       string  `json:"app"`
	Requests  int64   `json:"requests"`
	Errors    int64   `json:"errors"`
	AvgMs     float64 `json:"avg_ms"`
}

// DashboardSnapshot 返回仪表盘所需的实时指标汇总与趋势曲线。
type DashboardSnapshot struct {
	TotalRequests int64            `json:"total_requests"`
	TotalErrors   int64            `json:"total_errors"`
	ErrorRate     float64          `json:"error_rate"`
	P95Ms         float64          `json:"p95_ms"`
	Series        []SeriesPoint    `json:"series"`
	TopApps       []AppTrafficStat `json:"top_apps"`
}

// GatewayRequestRecord 描述一次网关请求及其归属的平台用户、工作空间与应用。
// 应用名在不同空间可重复，因此除 slug 外必须携带数字 ID 与平台用户 uid 供日志精确归属过滤。
type GatewayRequestRecord struct {
	UserID      int64   // 平台用户 uid（工作空间所有者）
	WorkspaceID int64   // 工作空间 ID
	AppID       int64   // 应用 ID
	Workspace   string  // 工作空间 slug
	App         string  // 应用 slug
	Category    string  // 计费分类：fn / static / cron（留空默认 fn）
	Method      string  // HTTP 方法
	Path        string  // 请求路径
	Status      int     // 响应状态码
	LatencyMs   float64 // 耗时（毫秒）
	EgressBytes int64   // 响应出网字节数
}

// UsageEventRecord 描述非网关请求产生的资源消耗事件（数据层 SQL/KV 读写、云存储上传/下载）。
type UsageEventRecord struct {
	UserID      int64   // 平台用户 uid
	WorkspaceID int64   // 工作空间 ID
	AppID       int64   // 应用 ID
	Workspace   string  // 工作空间 slug
	App         string  // 应用 slug
	Category    string  // 计费分类：data / storage
	Operation   string  // 操作类型：kv_read / kv_write / sql_read / sql_write / storage_upload / storage_download
	Target      string  // 归因目标（KV 键名 / 脱敏 SQL 摘要 / 文件路径，自动截断）
	Method      string  // HTTP 方法（可选）
	Path        string  // 请求路径（可选）
	Status      int     // 状态码（默认 200）
	LatencyMs   float64 // 耗时（毫秒）
	EgressBytes int64   // 出网字节数（云存储下载等）
	DBRU        int64   // 数据库读单元
	DBWU        int64   // 数据库写单元
}

type minuteBucket struct {
	minuteUnix int64
	requests   int64
	errors     int64
	latencies  []float64
	perApp     map[string]*appBucket
}

type appBucket struct {
	workspace string
	app       string
	requests  int64
	errors    int64
	sumMs     float64
}

type pendingLog struct {
	tsNano      int64
	severity    string
	body        string
	userID      int64
	workspaceID int64
	appID       int64
	app         string
	category    string
	operation   string
	target      string
	method      string
	path        string
	status      int
	latencyMs   float64
	egressBytes int64
	dbRU        int64
	dbWU        int64
}

// Manager 维护实时滑动窗口、异步有界 OTLP 排队导出引擎、预聚合 Redis 刷写缓冲与热配置状态。
type Manager struct {
	mu                 sync.RWMutex
	cfg                OTLPConfig
	buckets            [60]*minuteBucket
	logQueue           *PriorityQueue[pendingLog]
	pendingRedisDeltas map[string]*redisMinuteDelta // 本地分钟级预聚合缓冲，定时批量刷写共享 Redis
	lastFlushReq       int64
	lastFlushErr       int64
	totalReq           int64
	totalErr           int64
	started            bool
	httpClient         *http.Client
}

var (
	defaultMgrOnce sync.Once
	defaultMgr     *Manager
)

func newPendingLogQueue() *PriorityQueue[pendingLog] {
	return NewPriorityQueue(
		maxPendingLogQueue,
		maxLogBackoff,
		func(it pendingLog) bool { return it.status >= 400 },
		func(it pendingLog) bool { return it.status > 0 && it.status < 400 },
	)
}

func (m *Manager) getLogQueue() *PriorityQueue[pendingLog] {
	m.mu.RLock()
	q := m.logQueue
	m.mu.RUnlock()
	if q != nil {
		return q
	}
	m.mu.Lock()
	if m.logQueue == nil {
		m.logQueue = newPendingLogQueue()
	}
	q = m.logQueue
	m.mu.Unlock()
	return q
}

// Default 返回全局唯一的遥测与指标管理器实例。
func Default() *Manager {
	defaultMgrOnce.Do(func() {
		defaultMgr = &Manager{
			cfg: OTLPConfig{
				Protocol:           "http",
				ServiceName:        "fndeck",
				MetricsIntervalSec: 15,
				EnableLogs:         true,
				EnableMetrics:      true,
				Headers:            map[string]string{},
			},
			logQueue:   newPendingLogQueue(),
			httpClient: &http.Client{Timeout: 8 * time.Second},
		}
		defaultMgr.startWorker()
	})
	return defaultMgr
}

// Configure 热更新 OTLP 上报配置，立即生效无需重启。
func (m *Manager) Configure(cfg OTLPConfig) {
	if strings.TrimSpace(cfg.Protocol) == "" {
		cfg.Protocol = "http"
	}
	if strings.TrimSpace(cfg.ServiceName) == "" {
		cfg.ServiceName = "fndeck"
	}
	if cfg.MetricsIntervalSec < 5 {
		cfg.MetricsIntervalSec = 15
	}
	if cfg.Headers == nil {
		cfg.Headers = map[string]string{}
	}
	m.mu.Lock()
	m.cfg = cfg
	m.mu.Unlock()
}

// CurrentConfig 返回当前生效配置副本（防止调用方误改内部 Headers map）。
func (m *Manager) CurrentConfig() OTLPConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cp := m.cfg
	cp.Headers = cloneHeaders(m.cfg.Headers)
	return cp
}

// Enabled 返回当前 OTLP 上报是否开启且配置了目标地址。
func (m *Manager) Enabled() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg.Enabled && (strings.TrimSpace(m.cfg.Endpoint) != "" ||
		strings.TrimSpace(m.cfg.LogsEndpoint) != "" ||
		strings.TrimSpace(m.cfg.MetricsEndpoint) != "")
}

// recordMinuteBucketLocked 将单次或聚合后的请求统计写入 60 分钟环形内存桶并暂存至 Redis 预聚合缓冲。
// 统一供中心网关 RecordGatewayRequest 与边缘批量上报 IngestEdgeMinuteStats 复用，杜绝统计口径分裂。
func (m *Manager) recordMinuteBucketLocked(minUnix int64, wsSlug, appSlug string, reqDelta, errDelta int64, sumMs float64, lats []float64) {
	slot := int((minUnix / 60) % 60)
	if slot < 0 {
		slot += 60
	}
	b := m.buckets[slot]
	if b == nil || b.minuteUnix != minUnix {
		b = &minuteBucket{
			minuteUnix: minUnix,
			perApp:     make(map[string]*appBucket),
		}
		m.buckets[slot] = b
	}
	b.requests += reqDelta
	b.errors += errDelta
	m.totalReq += reqDelta
	m.totalErr += errDelta
	for _, lat := range lats {
		// 每分钟最多保留 200 个延迟样本，严格控制内存上界
		if len(b.latencies) < 200 {
			b.latencies = append(b.latencies, lat)
		}
	}
	appKey := wsSlug + "/" + appSlug
	ab, ok := b.perApp[appKey]
	if !ok {
		ab = &appBucket{workspace: wsSlug, app: appSlug}
		b.perApp[appKey] = ab
	}
	ab.requests += reqDelta
	ab.errors += errDelta
	ab.sumMs += sumMs

	m.stageRedisDeltaLocked(minUnix, wsSlug, appSlug, reqDelta, errDelta, sumMs, lats)
}

// RecordGatewayRequest 记录一次应用泛域名网关请求（同时更新仪表盘滑动窗口与 OTLP 异步日志队列）。
func (m *Manager) RecordGatewayRequest(rec GatewayRequestRecord) {
	now := time.Now()
	minUnix := now.Truncate(time.Minute).Unix()
	var errDelta int64
	if rec.Status >= 400 {
		errDelta = 1
	}

	m.mu.Lock()
	m.recordMinuteBucketLocked(minUnix, rec.Workspace, rec.App, 1, errDelta, rec.LatencyMs, []float64{rec.LatencyMs})
	logEnabled := m.cfg.Enabled && m.cfg.EnableLogs
	m.mu.Unlock()

	if logEnabled {
		category := normalizeCategory(rec.Category, CategoryFn)
		target := truncateLogField(rec.Path, 180)
		m.getLogQueue().Enqueue(pendingLog{
			tsNano:      now.UnixNano(),
			severity:    severityFromStatus(rec.Status),
			body:        truncateLogField(fmt.Sprintf("%s %s -> %d (%.1fms, %dB)", rec.Method, target, rec.Status, rec.LatencyMs, rec.EgressBytes), 256),
			userID:      rec.UserID,
			workspaceID: rec.WorkspaceID,
			appID:       rec.AppID,
			app:         rec.App,
			category:    category,
			operation:   strings.ToUpper(strings.TrimSpace(rec.Method)),
			target:      target,
			method:      rec.Method,
			path:        target,
			status:      rec.Status,
			latencyMs:   round1(rec.LatencyMs),
			egressBytes: maxInt64Zero(rec.EgressBytes),
		})
	}
}

// RecordUsageEvent 记录一次非网关扣费事件（内置 SQL/KV 读写或云存储上传/下载），仅异步推往 OTLP。
func (m *Manager) RecordUsageEvent(rec UsageEventRecord) {
	if rec.AppID <= 0 {
		return
	}
	m.mu.RLock()
	logEnabled := m.cfg.Enabled && m.cfg.EnableLogs
	m.mu.RUnlock()
	if !logEnabled {
		return
	}

	now := time.Now()
	category := normalizeCategory(rec.Category, CategoryData)
	op := strings.TrimSpace(rec.Operation)
	target := truncateLogField(rec.Target, 180)
	status := rec.Status
	if status <= 0 {
		status = http.StatusOK
	}

	var body string
	switch category {
	case CategoryData:
		body = fmt.Sprintf("%s %s (RU=%d WU=%d %.1fms)", op, target, rec.DBRU, rec.DBWU, rec.LatencyMs)
	case CategoryStorage:
		body = fmt.Sprintf("%s %s (%dB %.1fms)", op, target, rec.EgressBytes, rec.LatencyMs)
	default:
		body = fmt.Sprintf("%s %s (%.1fms)", op, target, rec.LatencyMs)
	}

	m.getLogQueue().Enqueue(pendingLog{
		tsNano:      now.UnixNano(),
		severity:    severityFromStatus(status),
		body:        truncateLogField(body, 256),
		userID:      rec.UserID,
		workspaceID: rec.WorkspaceID,
		appID:       rec.AppID,
		app:         rec.App,
		category:    category,
		operation:   op,
		target:      target,
		method:      rec.Method,
		path:        truncateLogField(rec.Path, 180),
		status:      status,
		latencyMs:   round1(rec.LatencyMs),
		egressBytes: maxInt64Zero(rec.EgressBytes),
		dbRU:        maxInt64Zero(rec.DBRU),
		dbWU:        maxInt64Zero(rec.DBWU),
	})
}

// Snapshot 汇总最近 minutes 分钟（1~60）的实时流量趋势与活跃应用排行。
// 多副本集群启用共享 Redis 时优先聚合全局 Redis 指标，未启用时自动回落至本地内存窗口。
func (m *Manager) Snapshot(minutes int) DashboardSnapshot {
	if minutes <= 0 || minutes > 60 {
		minutes = 60
	}
	// 查询前顺手将本地未刷写的分钟预聚合增量立即刷新到 Redis，保证实时仪表盘无 2 秒延迟感。
	m.flushRedisDeltas()
	if snap, ok := snapshotFromRedis(minutes); ok {
		return snap
	}
	nowMin := time.Now().Truncate(time.Minute)
	startMin := nowMin.Add(-time.Duration(minutes-1) * time.Minute)

	m.mu.RLock()
	defer m.mu.RUnlock()

	bucketByMin := make(map[int64]*minuteBucket, 60)
	for _, b := range m.buckets {
		if b != nil {
			bucketByMin[b.minuteUnix] = b
		}
	}

	var (
		totalReq  int64
		totalErr  int64
		allLat    []float64
		appAggMap = make(map[string]*appBucket)
		series    = make([]SeriesPoint, 0, minutes)
	)
	for i := 0; i < minutes; i++ {
		t := startMin.Add(time.Duration(i) * time.Minute)
		pt := SeriesPoint{Time: t.Format("15:04")}
		if b, ok := bucketByMin[t.Unix()]; ok {
			pt.Requests = b.requests
			pt.Errors = b.errors
			pt.P95Ms = calcP95(b.latencies)
			totalReq += b.requests
			totalErr += b.errors
			allLat = append(allLat, b.latencies...)
			for k, ab := range b.perApp {
				agg, exists := appAggMap[k]
				if !exists {
					agg = &appBucket{workspace: ab.workspace, app: ab.app}
					appAggMap[k] = agg
				}
				agg.requests += ab.requests
				agg.errors += ab.errors
				agg.sumMs += ab.sumMs
			}
		}
		series = append(series, pt)
	}
	return buildDashboardSnapshot(totalReq, totalErr, allLat, series, appAggMap)
}

// buildDashboardSnapshot 统一构建仪表盘汇总结构与 Top10 热门应用排行（本地内存与 Redis 聚合共用）。
func buildDashboardSnapshot(totalReq, totalErr int64, allLat []float64, series []SeriesPoint, appAggMap map[string]*appBucket) DashboardSnapshot {
	topApps := make([]AppTrafficStat, 0, len(appAggMap))
	for _, ab := range appAggMap {
		avg := 0.0
		if ab.requests > 0 {
			avg = round1(ab.sumMs / float64(ab.requests))
		}
		topApps = append(topApps, AppTrafficStat{
			Workspace: ab.workspace,
			App:       ab.app,
			Requests:  ab.requests,
			Errors:    ab.errors,
			AvgMs:     avg,
		})
	}
	sort.Slice(topApps, func(i, j int) bool {
		if topApps[i].Requests != topApps[j].Requests {
			return topApps[i].Requests > topApps[j].Requests
		}
		return topApps[i].Errors > topApps[j].Errors
	})
	if len(topApps) > 10 {
		topApps = topApps[:10]
	}

	errRate := 0.0
	if totalReq > 0 {
		errRate = round1(float64(totalErr) * 100.0 / float64(totalReq))
	}
	return DashboardSnapshot{
		TotalRequests: totalReq,
		TotalErrors:   totalErr,
		ErrorRate:     errRate,
		P95Ms:         calcP95(allLat),
		Series:        series,
		TopApps:       topApps,
	}
}

// SendTestProbe 向指定 OTLP 配置发送真实测试日志与测试指标，返回各目标响应结果用于前端连通性自检。
func (m *Manager) SendTestProbe(ctx context.Context, cfg OTLPConfig) (map[string]any, error) {
	if strings.TrimSpace(cfg.ServiceName) == "" {
		cfg.ServiceName = "fndeck"
	}
	logsURL, metricsURL := resolveOTLPEndpoints(cfg)
	if logsURL == "" && metricsURL == "" {
		return nil, gerror.New("请先填写 OTLP Endpoint 地址")
	}

	out := map[string]any{}
	if cfg.EnableLogs && logsURL != "" {
		probeLog := pendingLog{
			tsNano:   time.Now().UnixNano(),
			severity: "INFO",
			body:     "fndeck OTLP connectivity test probe log",
		}
		status, err := m.pushOTLPLogs(ctx, cfg, logsURL, []pendingLog{probeLog})
		if err != nil {
			return nil, gerror.Wrapf(err, "OTLP Logs 探针发送失败（%s）", logsURL)
		}
		out["logs_url"] = logsURL
		out["logs_http_status"] = status
	}
	if cfg.EnableMetrics && metricsURL != "" {
		status, err := m.pushOTLPMetrics(ctx, cfg, metricsURL, 1, 0)
		if err != nil {
			return nil, gerror.Wrapf(err, "OTLP Metrics 探针发送失败（%s）", metricsURL)
		}
		out["metrics_url"] = metricsURL
		out["metrics_http_status"] = status
	}
	return out, nil
}

func (m *Manager) startWorker() {
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return
	}
	m.started = true
	m.mu.Unlock()

	go func() {
		logTicker := time.NewTicker(3 * time.Second)
		redisTicker := time.NewTicker(2 * time.Second)
		metricTicker := time.NewTicker(15 * time.Second)
		defer logTicker.Stop()
		defer redisTicker.Stop()
		defer metricTicker.Stop()
		for {
			select {
			case <-redisTicker.C:
				m.flushRedisDeltas()
			case <-logTicker.C:
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				m.flushLogsStep(ctx, false)
				cancel()
			case <-metricTicker.C:
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				m.flushMetricsStep(ctx)
				cancel()
			}
		}
	}()
}

func (m *Manager) flushOnce() {
	m.flushRedisDeltas()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	m.flushLogsStep(ctx, true)
	m.flushMetricsStep(ctx)
}

func normalizeCategory(cat, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case CategoryFn, CategoryCron, CategoryStatic, CategoryData, CategoryStorage:
		return strings.ToLower(strings.TrimSpace(cat))
	default:
		return fallback
	}
}

func severityFromStatus(status int) string {
	if status >= 500 {
		return "ERROR"
	}
	if status >= 400 {
		return "WARN"
	}
	return "INFO"
}

func truncateLogField(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

func maxInt64Zero(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

func calcP95(samples []float64) float64 {
	if len(samples) == 0 {
		return 0
	}
	cp := make([]float64, len(samples))
	copy(cp, samples)
	sort.Float64s(cp)
	idx := int(float64(len(cp)-1) * 0.95)
	if idx < 0 {
		idx = 0
	}
	return round1(cp[idx])
}

func round1(v float64) float64 {
	return float64(int64(v*10+0.5)) / 10
}
