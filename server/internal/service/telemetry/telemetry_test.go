package telemetry

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

func decodeRequestJSON(r *http.Request, dst any) error {
	var reader io.Reader = r.Body
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		gz, err := gzip.NewReader(r.Body)
		if err != nil {
			return err
		}
		defer gz.Close()
		reader = gz
	}
	return json.NewDecoder(reader).Decode(dst)
}

func extractAttrs(raw []any) map[string]string {
	out := make(map[string]string)
	for _, attr := range raw {
		entry, _ := attr.(map[string]any)
		key, _ := entry["key"].(string)
		val, _ := entry["value"].(map[string]any)
		if s, ok := val["stringValue"].(string); ok {
			out[key] = s
		} else if i, ok := val["intValue"].(string); ok {
			out[key] = i
		}
	}
	return out
}

func TestTelemetrySnapshotAndOTLPProbe(t *testing.T) {
	// 显式关闭 Redis 客户端，保证本单测稳定验证本地内存窗口降级路径（不受 CI 共享 Redis 影响）
	t.Setenv("FNDECK_REDIS_URL", "")
	redisclient.Reset()
	t.Cleanup(redisclient.Reset)

	mgr := &Manager{
		httpClient: &http.Client{},
	}
	// 先热启用日志上报，确保 RecordGatewayRequest 与 RecordUsageEvent 将四类扣费事件写入异步队列。
	mgr.Configure(OTLPConfig{
		Enabled:    true,
		EnableLogs: true,
	})
	mgr.RecordGatewayRequest(GatewayRequestRecord{
		UserID: 1001, WorkspaceID: 42, AppID: 9009,
		Workspace: "admin", App: "demo-app", Category: CategoryFn,
		Method: "GET", Path: "/hello", Status: 200, LatencyMs: 12.5, EgressBytes: 4096,
	})
	mgr.RecordGatewayRequest(GatewayRequestRecord{
		UserID: 1001, WorkspaceID: 42, AppID: 9009,
		Workspace: "admin", App: "demo-app", Category: CategoryStatic,
		Method: "GET", Path: "/assets/app.js", Status: 500, LatencyMs: 48.0, EgressBytes: 81920,
	})
	mgr.RecordUsageEvent(UsageEventRecord{
		UserID: 1001, WorkspaceID: 42, AppID: 9009,
		Workspace: "admin", App: "demo-app", Category: CategoryData,
		Operation: "sql_read", Target: "SELECT id FROM scores LIMIT 10",
		Method: "POST", Path: "/data/v1/sql", Status: 200, LatencyMs: 8.2, DBRU: 3, DBWU: 0,
	})
	mgr.RecordUsageEvent(UsageEventRecord{
		UserID: 1001, WorkspaceID: 42, AppID: 9009,
		Workspace: "admin", App: "demo-app", Category: CategoryStorage,
		Operation: "storage_download", Target: "images/banner.png",
		Method: "GET", Path: "/files/9009/images/banner.png", Status: 200, LatencyMs: 15.0, EgressBytes: 512000,
	})

	snap := mgr.Snapshot(15)
	if snap.TotalRequests != 2 || snap.TotalErrors != 1 || len(snap.Series) != 15 {
		t.Fatalf("仪表盘快照统计异常: %+v", snap)
	}
	if len(snap.TopApps) != 1 || snap.TopApps[0].App != "demo-app" {
		t.Fatalf("热门应用排行异常: %+v", snap.TopApps)
	}

	var logsHit, metricsHit int32
	var gotLogStream, gotMetricStream string
	var gotRecords []map[string]any
	var sawGzip bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Basic dGVzdA==" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
			sawGzip = true
		}
		var body map[string]any
		if err := decodeRequestJSON(r, &body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/api/default/v1/logs":
			if _, ok := body["resourceLogs"]; ok {
				gotLogStream = r.Header.Get("stream-name")
				resourceLogs, _ := body["resourceLogs"].([]any)
				if len(resourceLogs) > 0 {
					rl, _ := resourceLogs[0].(map[string]any)
					scopeLogs, _ := rl["scopeLogs"].([]any)
					if len(scopeLogs) > 0 {
						sl, _ := scopeLogs[0].(map[string]any)
						records, _ := sl["logRecords"].([]any)
						if len(gotRecords) == 0 {
							for _, rec := range records {
								if m, ok := rec.(map[string]any); ok {
									gotRecords = append(gotRecords, m)
								}
							}
						}
					}
				}
				atomic.AddInt32(&logsHit, 1)
				w.WriteHeader(http.StatusOK)
				return
			}
		case "/api/default/v1/metrics":
			if _, ok := body["resourceMetrics"]; ok {
				gotMetricStream = r.Header.Get("stream-name")
				atomic.AddInt32(&metricsHit, 1)
				w.WriteHeader(http.StatusOK)
				return
			}
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	// 真实日志异步批量上报必须携带归属属性、分类、出网字节与 RU/WU，且超过 1KB 自动启用 gzip 压缩。
	mgr.Configure(OTLPConfig{
		Enabled:    true,
		EnableLogs: true,
		Endpoint:   srv.URL + "/api/default",
		StreamName: "fndeck_access_logs",
		Headers:    map[string]string{"Authorization": "Basic dGVzdA=="},
	})
	mgr.flushOnce()
	if !sawGzip {
		t.Fatalf("批量日志超过 1KB 应自动启用 gzip 压缩")
	}
	if len(gotRecords) != 4 {
		t.Fatalf("期望收到 4 条分类扣费事件，实际 %d", len(gotRecords))
	}

	fnAttrs := extractAttrs(gotRecords[0]["attributes"].([]any))
	wantFn := map[string]string{
		"fndeck.user_id":      "1001",
		"fndeck.workspace_id": "42",
		"fndeck.app_id":       "9009",
		"fndeck.app":          "demo-app",
		"fndeck.category":     "fn",
		"fndeck.egress_bytes": "4096",
	}
	for key, want := range wantFn {
		if fnAttrs[key] != want {
			t.Fatalf("云函数日志缺少属性 %s: want=%q seen=%q", key, want, fnAttrs[key])
		}
	}
	if _, exists := fnAttrs["fndeck.workspace"]; exists {
		t.Fatalf("已有用户 ID 与空间 ID，不应再上报冗余属性 fndeck.workspace: %+v", fnAttrs)
	}

	dataAttrs := extractAttrs(gotRecords[2]["attributes"].([]any))
	if dataAttrs["fndeck.category"] != "data" || dataAttrs["fndeck.operation"] != "sql_read" || dataAttrs["fndeck.db_ru"] != "3" {
		t.Fatalf("数据读写日志属性异常: %+v", dataAttrs)
	}

	storageAttrs := extractAttrs(gotRecords[3]["attributes"].([]any))
	if storageAttrs["fndeck.category"] != "storage" || storageAttrs["fndeck.operation"] != "storage_download" || storageAttrs["fndeck.egress_bytes"] != "512000" {
		t.Fatalf("云存储日志属性异常: %+v", storageAttrs)
	}

	detail, err := mgr.SendTestProbe(context.Background(), OTLPConfig{
		Enabled:       true,
		EnableLogs:    true,
		EnableMetrics: true,
		Endpoint:      srv.URL + "/api/default",
		ServiceName:   "fndeck-test",
		StreamName:    "fndeck_access_logs",
		Headers:       map[string]string{"Authorization": "Basic dGVzdA=="},
	})
	if err != nil {
		t.Fatalf("OTLP 探针测试失败: %v", err)
	}
	if atomic.LoadInt32(&logsHit) != 2 || atomic.LoadInt32(&metricsHit) != 1 {
		t.Fatalf("期望 logs 收到批量+探针共 2 次、metrics 收到 1 次探针，实际 logs=%d metrics=%d detail=%+v", logsHit, metricsHit, detail)
	}
	if gotLogStream != "fndeck_access_logs" {
		t.Fatalf("日志上报 stream-name 不符合预期: got=%q", gotLogStream)
	}
	if gotMetricStream != "" {
		t.Fatalf("指标上报不应携带 stream-name: got=%q", gotMetricStream)
	}

	// 未配置 StreamName 时回落到历史自定义 Headers 中的 stream-name（若存在）。
	gotLogStream = ""
	_, err = mgr.SendTestProbe(context.Background(), OTLPConfig{
		Enabled:    true,
		EnableLogs: true,
		Endpoint:   srv.URL + "/api/default",
		Headers:    map[string]string{"Authorization": "Basic dGVzdA==", "stream-name": "legacy_stream"},
	})
	if err != nil {
		t.Fatalf("OTLP 探针测试失败（历史 Headers 回落）: %v", err)
	}
	if gotLogStream != "legacy_stream" {
		t.Fatalf("未配置 StreamName 时应回落 Headers 中的 stream-name: got=%q", gotLogStream)
	}
}

func TestOpenObserveQueryAndAnalysisProxy(t *testing.T) {
	var seenMicroTimestamps bool
	var seenStreamHeader string
	var seenTenantIsolation bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/default/_search" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		seenStreamHeader = r.Header.Get("stream-name")
		var req struct {
			Query struct {
				SQL       string `json:"sql"`
				StartTime int64  `json:"start_time"`
				EndTime   int64  `json:"end_time"`
			} `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// 必须使用 16 位微秒时间戳（而非 13 位毫秒）
		if req.Query.StartTime > 1e15 && req.Query.EndTime > req.Query.StartTime {
			seenMicroTimestamps = true
		}
		if strings.Contains(req.Query.SQL, "fndeck_user_id = 7") &&
			strings.Contains(req.Query.SQL, "fndeck_app_id = 9") &&
			!strings.Contains(req.Query.SQL, "fndeck_workspace") &&
			strings.Contains(req.Query.SQL, `FROM "fndeck_custom"`) {
			seenTenantIsolation = true
		}

		sql := req.Query.SQL
		var hits []map[string]any
		switch {
		case strings.Contains(sql, "GROUP BY fndeck_category, fndeck_target"):
			hits = []map[string]any{
				{"category": "static", "target": "/bundle.js", "cnt": 20, "egress_bytes": 204800},
			}
		case strings.Contains(sql, "fndeck_category IN ('fn', 'cron')"):
			hits = []map[string]any{
				{"category": "fn", "target": "/api/chat", "cnt": 10, "err_cnt": 1, "total_ms": 1500.0, "avg_ms": 150.0},
			}
		case strings.Contains(sql, "fndeck_category = 'data'"):
			hits = []map[string]any{
				{"operation": "sql_read", "target": "SELECT * FROM users", "cnt": 30, "db_ru": 60, "db_wu": 0},
			}
		case strings.Contains(sql, "histogram(_timestamp"):
			bucketStr := time.Now().UTC().Truncate(time.Hour).Add(-time.Hour).Format("2006-01-02T15:04:05")
			hits = []map[string]any{
				{"bucket": bucketStr, "cnt": 60, "err_cnt": 1, "egress_bytes": 210000, "data_units": 60},
			}
		case strings.Contains(sql, "GROUP BY fndeck_category"):
			hits = []map[string]any{
				{"category": "fn", "cnt": 10, "err_cnt": 1, "egress_bytes": 5200, "db_ru": 0, "db_wu": 0, "avg_ms": 150.0},
				{"category": "static", "cnt": 20, "err_cnt": 0, "egress_bytes": 204800, "db_ru": 0, "db_wu": 0, "avg_ms": 2.0},
				{"category": "data", "cnt": 30, "err_cnt": 0, "egress_bytes": 0, "db_ru": 60, "db_wu": 12, "avg_ms": 4.0},
			}
		default:
			hits = []map[string]any{
				{"_timestamp": int64(1798119215417224), "fndeck_category": "data", "fndeck_target": "kv:rank", "fndeck_db_ru": 2},
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"hits": hits})
	}))
	defer srv.Close()

	mgr := &Manager{httpClient: &http.Client{}}
	// 测试通过历史 Headers 中的 stream-name 回落，确保与上报端一致
	mgr.Configure(OTLPConfig{
		Enabled:    true,
		EnableLogs: true,
		Endpoint:   srv.URL + "/api/default",
		Headers:    map[string]string{"stream-name": "fndeck_custom"},
	})

	analysis, err := mgr.QueryAppAnalysis(context.Background(), "ws1", "app1", 7, 9, "24h", 0)
	if err != nil {
		t.Fatalf("QueryAppAnalysis 失败: %v", err)
	}
	if !seenMicroTimestamps || !seenTenantIsolation || seenStreamHeader != "fndeck_custom" {
		t.Fatalf("代理请求校验失败: micro=%v tenant=%v stream=%q", seenMicroTimestamps, seenTenantIsolation, seenStreamHeader)
	}
	if !analysis.Enabled || analysis.TotalEvents != 60 || analysis.TotalErrors != 1 || analysis.TotalEgressBytes != 210000 || analysis.TotalDBRU != 60 || analysis.TotalDBWU != 12 {
		t.Fatalf("分析聚合汇总异常: %+v", analysis)
	}
	if len(analysis.TopEgress) != 1 || len(analysis.TopLatency) != 1 || len(analysis.TopDataOps) != 1 || len(analysis.Series) < 24 {
		t.Fatalf("Top 榜单或连续 24 小时趋势分桶数量异常: series=%d analysis=%+v", len(analysis.Series), analysis)
	}
	var seriesSum int64
	for _, pt := range analysis.Series {
		seriesSum += pt.Count
		if pt.Start == "" || pt.End == "" {
			t.Fatalf("时间桶缺少精确起止时间 Start/End，无法支持前端点击下钻: %+v", pt)
		}
	}
	if seriesSum != 60 {
		t.Fatalf("补零后的连续时间桶总量应保留原非空桶数据 60，实际 %d", seriesSum)
	}

	logs, err := mgr.QueryAccessLogs(context.Background(), AccessLogQuery{
		UserID: 7, AppID: 9, Workspace: "ws1", App: "app1",
		Category: CategoryData, StatusGroup: "all", Keyword: "rank",
		From: time.Now().Add(-time.Hour), To: time.Now(), Limit: 20,
	})
	if err != nil || len(logs) != 1 {
		t.Fatalf("QueryAccessLogs 失败: len=%d err=%v", len(logs), err)
	}
}

func TestOpenObserveLegacySchemaFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query struct {
				SQL string `json:"sql"`
			} `json:"query"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if strings.Contains(req.Query.SQL, "fndeck_category") || strings.Contains(req.Query.SQL, "fndeck_egress_bytes") || strings.Contains(req.Query.SQL, "fndeck_target") {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 20004, "message": "unknown field 'fndeck_category'"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"hits": []map[string]any{{"category": "fn", "cnt": 5, "err_cnt": 1}},
		})
	}))
	defer srv.Close()

	mgr := &Manager{httpClient: &http.Client{}}
	mgr.Configure(OTLPConfig{
		Enabled:    true,
		EnableLogs: true,
		Endpoint:   srv.URL + "/api/default",
		StreamName: "fndeck",
	})

	analysis, err := mgr.QueryAppAnalysis(context.Background(), "ws1", "app1", 1, 2, "1h", 0)
	if err != nil {
		t.Fatalf("旧版流缺列应自动降级而非报错: %v", err)
	}
	if analysis.TotalEvents != 5 || analysis.Warning == "" {
		t.Fatalf("降级结果不符合预期: %+v", analysis)
	}

	logs, err := mgr.QueryAccessLogs(context.Background(), AccessLogQuery{
		UserID: 1, AppID: 2, Workspace: "ws1", App: "app1",
		Category: CategoryData, Keyword: "hello",
		From: time.Now().Add(-time.Hour), To: time.Now(),
	})
	if err != nil || len(logs) != 1 {
		t.Fatalf("旧版流明细查询应自动降级: len=%d err=%v", len(logs), err)
	}
}

func TestTelemetryRedisAggregation(t *testing.T) {
	redisclient.Reset()
	t.Cleanup(redisclient.Reset)

	rdb := redisclient.Default()
	if rdb == nil {
		t.Skip("未配置 FNDECK_REDIS_URL，跳过 Redis 指标聚合集成测试")
	}

	ctx := context.Background()
	minUnix := time.Now().Truncate(time.Minute).Unix()
	keys := []string{telSumKey(minUnix), telLatKey(minUnix), telAppsKey(minUnix)}
	_ = rdb.Del(ctx, keys...).Err()
	t.Cleanup(func() {
		_ = rdb.Del(context.Background(), keys...).Err()
	})

	mgr := &Manager{}
	mgr.mu.Lock()
	mgr.stageRedisDeltaLocked(minUnix, "ws-cluster", "app-alpha", 1, 0, 15.0, []float64{15.0})
	mgr.stageRedisDeltaLocked(minUnix, "ws-cluster", "app-alpha", 1, 1, 85.0, []float64{85.0})
	mgr.mu.Unlock()
	mgr.flushRedisDeltas()

	snap, ok := snapshotFromRedis(15)
	if !ok {
		t.Fatalf("启用 Redis 时 snapshotFromRedis 应返回 ok=true")
	}
	if snap.TotalRequests < 2 || snap.TotalErrors < 1 || len(snap.Series) != 15 {
		t.Fatalf("Redis 聚合指标统计异常: %+v", snap)
	}
	found := false
	for _, app := range snap.TopApps {
		if app.Workspace == "ws-cluster" && app.App == "app-alpha" && app.Requests >= 2 && app.Errors >= 1 {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("Redis 聚合热门应用榜未包含测试应用: %+v", snap.TopApps)
	}
}
