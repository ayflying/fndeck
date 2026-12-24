// Package telemetry 提供网关实时指标环形统计窗口（支撑仪表盘趋势图）与标准 OTLP/HTTP 日志/指标热导出能力。
package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
)

// OTLPConfig 定义系统管理中可动态热更新的 OTLP 可观测性配置。
type OTLPConfig struct {
	Enabled            bool              `json:"enabled"`
	EnableLogs         bool              `json:"enable_logs"`
	EnableMetrics      bool              `json:"enable_metrics"`
	Protocol           string            `json:"protocol"`             // http（推荐，兼容 OpenObserve）
	Endpoint           string            `json:"endpoint"`             // 基础地址，如 http://openobserve:5080/api/default
	LogsEndpoint       string            `json:"logs_endpoint"`        // 可选独立日志上报完整 URL
	MetricsEndpoint    string            `json:"metrics_endpoint"`     // 可选独立指标上报完整 URL
	ServiceName        string            `json:"service_name"`         // 默认 fndeck
	StreamName         string            `json:"stream_name"`          // 可选独立日志流名，对应 OpenObserve 的 stream-name 请求头
	MetricsIntervalSec int               `json:"metrics_interval_sec"` // 默认 15 秒
	Headers            map[string]string `json:"headers"`              // 含 Authorization、organization 等（密文落盘）
	ExternalURLTpl     string            `json:"external_url_tpl"`     // 可选外部可观测平台跳转模板，如 https://o2.example.com/web/logs?app={app}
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

// AppAccessSnapshot 是单个应用的访问与性能统计，数据窗口最多保留 90 分钟。
type AppAccessSnapshot struct {
	Workspace   string           `json:"workspace"`
	App         string           `json:"app"`
	Requests    int64            `json:"requests"`
	Errors      int64            `json:"errors"`
	ErrorRate   float64          `json:"error_rate"`
	AvgMs       float64          `json:"avg_ms"`
	P95Ms       float64          `json:"p95_ms"`
	Series      []SeriesPoint    `json:"series"`
	StatusCodes map[string]int64 `json:"status_codes"`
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
	Method      string  // HTTP 方法
	Path        string  // 请求路径
	Status      int     // 响应状态码
	LatencyMs   float64 // 耗时（毫秒）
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
	latencies []float64
	statuses  map[string]int64
}

type pendingLog struct {
	tsNano      int64
	severity    string
	body        string
	userID      int64
	workspaceID int64
	appID       int64
	workspace   string
	app         string
	method      string
	path        string
	status      int
	latencyMs   float64
}

// Manager 维护实时滑动窗口、异步 OTLP 导出队列与热配置状态。
type Manager struct {
	mu           sync.RWMutex
	cfg          OTLPConfig
	buckets      [60]*minuteBucket
	logQueue     []pendingLog
	lastFlushReq int64
	lastFlushErr int64
	totalReq     int64
	totalErr     int64
	started      bool
	httpClient   *http.Client
}

var (
	defaultMgrOnce sync.Once
	defaultMgr     *Manager
)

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

// CurrentConfig 返回当前生效配置副本（不含外部修改风险）。
func (m *Manager) CurrentConfig() OTLPConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cp := m.cfg
	cp.Headers = make(map[string]string, len(m.cfg.Headers))
	for k, v := range m.cfg.Headers {
		cp.Headers[k] = v
	}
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

// RecordGatewayRequest 记录一次应用泛域名网关请求（同时更新仪表盘滑动窗口与 OTLP 异步日志队列）。
// 归属身份字段（uid / 空间 ID / 应用 ID）随日志一并上报，便于按平台用户精确检索与隔离。
func (m *Manager) RecordGatewayRequest(rec GatewayRequestRecord) {
	now := time.Now()
	minUnix := now.Truncate(time.Minute).Unix()
	slot := int((minUnix / 60) % 60)
	if slot < 0 {
		slot += 60
	}

	m.mu.Lock()

	b := m.buckets[slot]
	if b == nil || b.minuteUnix != minUnix {
		b = &minuteBucket{
			minuteUnix: minUnix,
			perApp:     make(map[string]*appBucket),
		}
		m.buckets[slot] = b
	}
	b.requests++
	m.totalReq++
	if rec.Status >= 400 {
		b.errors++
		m.totalErr++
	}
	// 每分钟最多保留 200 个延迟样本，控制内存上界
	if len(b.latencies) < 200 {
		b.latencies = append(b.latencies, rec.LatencyMs)
	}
	appKey := rec.Workspace + "/" + rec.App
	ab, ok := b.perApp[appKey]
	if !ok {
		ab = &appBucket{workspace: rec.Workspace, app: rec.App}
		b.perApp[appKey] = ab
	}
	ab.requests++
	if rec.Status >= 400 {
		ab.errors++
	}
	ab.sumMs += rec.LatencyMs
	if len(ab.latencies) < 200 {
		ab.latencies = append(ab.latencies, rec.LatencyMs)
	}
	if ab.statuses == nil {
		ab.statuses = make(map[string]int64)
	}
	ab.statuses[strconv.Itoa(rec.Status)]++

	if m.cfg.Enabled && m.cfg.EnableLogs && len(m.logQueue) < 1000 {
		sev := "INFO"
		if rec.Status >= 500 {
			sev = "ERROR"
		} else if rec.Status >= 400 {
			sev = "WARN"
		}
		m.logQueue = append(m.logQueue, pendingLog{
			tsNano:      now.UnixNano(),
			severity:    sev,
			body:        fmt.Sprintf("%s %s -> %d (%.1fms)", rec.Method, rec.Path, rec.Status, rec.LatencyMs),
			userID:      rec.UserID,
			workspaceID: rec.WorkspaceID,
			appID:       rec.AppID,
			workspace:   rec.Workspace,
			app:         rec.App,
			method:      rec.Method,
			path:        rec.Path,
			status:      rec.Status,
			latencyMs:   rec.LatencyMs,
		})
	}
	m.mu.Unlock()

	// 同步写入共享 Redis 分钟桶（支持多副本 Hub 仪表盘全局指标一致，不持有进程锁）
	recordGatewayRequestRedis(minUnix, rec.Workspace, rec.App, rec.Status, rec.LatencyMs)
}

// Snapshot 汇总最近 minutes 分钟（1~60）的实时流量趋势与活跃应用排行。
// 多副本集群启用共享 Redis 时优先聚合全局 Redis 指标，未启用时自动回落至本地内存窗口。
func (m *Manager) Snapshot(minutes int) DashboardSnapshot {
	if minutes <= 0 || minutes > 60 {
		minutes = 60
	}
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
		return topApps[i].Requests > topApps[j].Requests
	})
	if len(topApps) > 10 {
		topApps = topApps[:10]
	}

	errRate := 0.0
	if totalReq > 0 {
		errRate = round1(float64(totalErr) * 100 / float64(totalReq))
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

// AppSnapshot 返回指定应用近 90 分钟内的访问与性能统计。
func (m *Manager) AppSnapshot(workspace, app string, minutes int) AppAccessSnapshot {
	if minutes <= 0 || minutes > 90 {
		minutes = 60
	}
	if snapshot, ok := appSnapshotFromRedis(workspace, app, minutes); ok {
		return snapshot
	}
	nowMin := time.Now().Truncate(time.Minute)
	startMin := nowMin.Add(-time.Duration(minutes-1) * time.Minute)
	out := AppAccessSnapshot{Workspace: workspace, App: app, Series: make([]SeriesPoint, 0, minutes), StatusCodes: map[string]int64{}}
	var allLat []float64
	m.mu.RLock()
	defer m.mu.RUnlock()
	for i := 0; i < minutes; i++ {
		t := startMin.Add(time.Duration(i) * time.Minute)
		pt := SeriesPoint{Time: t.Format("15:04")}
		if b := m.buckets[int((t.Unix()/60)%60)]; b != nil && b.minuteUnix == t.Unix() {
			if ab := b.perApp[workspace+"/"+app]; ab != nil {
				pt.Requests, pt.Errors = ab.requests, ab.errors
				out.Requests += ab.requests
				out.Errors += ab.errors
				out.AvgMs += ab.sumMs
				for code, count := range ab.statuses {
					out.StatusCodes[code] += count
				}
				pt.P95Ms = calcP95(ab.latencies)
				allLat = append(allLat, ab.latencies...)
			}
		}
		out.Series = append(out.Series, pt)
	}
	if out.Requests > 0 {
		out.ErrorRate = round1(float64(out.Errors) * 100 / float64(out.Requests))
		out.AvgMs = round1(out.AvgMs / float64(out.Requests))
	}
	out.P95Ms = round1(calcP95(allLat))
	return out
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
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			m.flushOnce()
		}
	}()
}

func (m *Manager) flushOnce() {
	m.mu.Lock()
	cfg := m.cfg
	if !cfg.Enabled {
		m.logQueue = nil
		m.mu.Unlock()
		return
	}
	logsBatch := m.logQueue
	m.logQueue = nil
	deltaReq := m.totalReq - m.lastFlushReq
	deltaErr := m.totalErr - m.lastFlushErr
	m.lastFlushReq = m.totalReq
	m.lastFlushErr = m.totalErr
	m.mu.Unlock()

	logsURL, metricsURL := resolveOTLPEndpoints(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	if cfg.EnableLogs && logsURL != "" && len(logsBatch) > 0 {
		_, _ = m.pushOTLPLogs(ctx, cfg, logsURL, logsBatch)
	}
	if cfg.EnableMetrics && metricsURL != "" && (deltaReq > 0 || deltaErr > 0) {
		_, _ = m.pushOTLPMetrics(ctx, cfg, metricsURL, deltaReq, deltaErr)
	}
}

func resolveOTLPEndpoints(cfg OTLPConfig) (logsURL, metricsURL string) {
	base := strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	logsURL = strings.TrimSpace(cfg.LogsEndpoint)
	metricsURL = strings.TrimSpace(cfg.MetricsEndpoint)
	if logsURL == "" && base != "" {
		if strings.HasSuffix(base, "/v1/logs") {
			logsURL = base
		} else {
			logsURL = base + "/v1/logs"
		}
	}
	if metricsURL == "" && base != "" {
		if strings.HasSuffix(base, "/v1/metrics") {
			metricsURL = base
		} else {
			metricsURL = base + "/v1/metrics"
		}
	}
	return logsURL, metricsURL
}

func (m *Manager) pushOTLPLogs(ctx context.Context, cfg OTLPConfig, targetURL string, batch []pendingLog) (int, error) {
	// 日志流名优先于自定义 Headers 中的 stream-name，避免历史配置与新字段冲突；未配置时不覆盖，沿用接收端默认流。
	headers := cloneHeaders(cfg.Headers)
	if stream := strings.TrimSpace(cfg.StreamName); stream != "" {
		headers["stream-name"] = stream
	}
	records := make([]map[string]any, 0, len(batch))
	for _, item := range batch {
		attrs := []map[string]any{}
		if item.userID > 0 {
			attrs = append(attrs, otlpIntKV("fndeck.user_id", item.userID))
		}
		if item.workspaceID > 0 {
			attrs = append(attrs, otlpIntKV("fndeck.workspace_id", item.workspaceID))
		}
		if item.appID > 0 {
			attrs = append(attrs, otlpIntKV("fndeck.app_id", item.appID))
		}
		if item.workspace != "" {
			attrs = append(attrs, otlpKV("fndeck.workspace", item.workspace))
		}
		if item.app != "" {
			attrs = append(attrs, otlpKV("fndeck.app", item.app))
		}
		if item.status > 0 {
			attrs = append(attrs, otlpIntKV("http.response.status_code", int64(item.status)))
		}
		if item.method != "" {
			attrs = append(attrs, otlpKV("http.request.method", item.method))
		}
		if item.path != "" {
			attrs = append(attrs, otlpKV("url.path", item.path))
		}
		if item.latencyMs > 0 {
			attrs = append(attrs, otlpFloatKV("fndeck.latency_ms", item.latencyMs))
		}
		records = append(records, map[string]any{
			"timeUnixNano": strconv.FormatInt(item.tsNano, 10),
			"severityText": item.severity,
			"body":         map[string]any{"stringValue": item.body},
			"attributes":   attrs,
		})
	}
	payload := map[string]any{
		"resourceLogs": []map[string]any{
			{
				"resource": map[string]any{
					"attributes": []map[string]any{otlpKV("service.name", cfg.ServiceName)},
				},
				"scopeLogs": []map[string]any{
					{
						"scope":      map[string]any{"name": "fndeck.gateway"},
						"logRecords": records,
					},
				},
			},
		},
	}
	return m.postOTLPJSON(ctx, targetURL, headers, payload)
}

func (m *Manager) pushOTLPMetrics(ctx context.Context, cfg OTLPConfig, targetURL string, reqDelta, errDelta int64) (int, error) {
	nowNano := strconv.FormatInt(time.Now().UnixNano(), 10)
	payload := map[string]any{
		"resourceMetrics": []map[string]any{
			{
				"resource": map[string]any{
					"attributes": []map[string]any{otlpKV("service.name", cfg.ServiceName)},
				},
				"scopeMetrics": []map[string]any{
					{
						"scope": map[string]any{"name": "fndeck.gateway"},
						"metrics": []map[string]any{
							{
								"name": "fndeck.gateway.requests",
								"sum": map[string]any{
									"aggregationTemporality": 1,
									"isMonotonic":            true,
									"dataPoints": []map[string]any{
										{"timeUnixNano": nowNano, "asInt": strconv.FormatInt(reqDelta, 10)},
									},
								},
							},
							{
								"name": "fndeck.gateway.errors",
								"sum": map[string]any{
									"aggregationTemporality": 1,
									"isMonotonic":            true,
									"dataPoints": []map[string]any{
										{"timeUnixNano": nowNano, "asInt": strconv.FormatInt(errDelta, 10)},
									},
								},
							},
						},
					},
				},
			},
		},
	}
	return m.postOTLPJSON(ctx, targetURL, cfg.Headers, payload)
}

func (m *Manager) postOTLPJSON(ctx context.Context, targetURL string, headers map[string]string, payload any) (int, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			req.Header.Set(strings.TrimSpace(k), strings.TrimSpace(v))
		}
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, gerror.Newf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return resp.StatusCode, nil
}

func cloneHeaders(src map[string]string) map[string]string {
	out := make(map[string]string, len(src)+1)
	for k, v := range src {
		out[k] = v
	}
	return out
}

func otlpKV(k, v string) map[string]any {
	return map[string]any{
		"key":   k,
		"value": map[string]any{"stringValue": v},
	}
}

func otlpIntKV(k string, v int64) map[string]any {
	return map[string]any{
		"key":   k,
		"value": map[string]any{"intValue": strconv.FormatInt(v, 10)},
	}
}

func otlpFloatKV(k string, v float64) map[string]any {
	return map[string]any{
		"key":   k,
		"value": map[string]any{"doubleValue": v},
	}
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
