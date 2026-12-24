package telemetry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

func TestTelemetrySnapshotAndOTLPProbe(t *testing.T) {
	// 显式关闭 Redis 客户端，保证本单测稳定验证本地内存窗口降级路径（不受 CI 共享 Redis 影响）
	t.Setenv("FNDECK_REDIS_URL", "")
	redisclient.Reset()
	t.Cleanup(redisclient.Reset)

	mgr := &Manager{
		httpClient: &http.Client{},
	}
	// 先热启用日志上报，确保 RecordGatewayRequest 将真实网关日志写入异步队列。
	mgr.Configure(OTLPConfig{
		Enabled:    true,
		EnableLogs: true,
	})
	mgr.RecordGatewayRequest(GatewayRequestRecord{
		UserID: 1001, WorkspaceID: 42, AppID: 9009,
		Workspace: "admin", App: "demo-app",
		Method: "GET", Path: "/hello", Status: 200, LatencyMs: 12.5,
	})
	mgr.RecordGatewayRequest(GatewayRequestRecord{
		UserID: 1001, WorkspaceID: 42, AppID: 9009,
		Workspace: "admin", App: "demo-app",
		Method: "POST", Path: "/save", Status: 500, LatencyMs: 48.0,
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
	var gotLogAttrs []any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Basic dGVzdA==" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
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
						if len(records) > 0 {
							rec, _ := records[0].(map[string]any)
							gotLogAttrs, _ = rec["attributes"].([]any)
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

	// 真实网关日志异步批量上报必须携带平台用户 uid、工作空间 ID 与应用 ID，避免应用名重复导致归属歧义。
	mgr.Configure(OTLPConfig{
		Enabled:    true,
		EnableLogs: true,
		Endpoint:   srv.URL + "/api/default",
		StreamName: "fndeck_access_logs",
		Headers:    map[string]string{"Authorization": "Basic dGVzdA=="},
	})
	mgr.flushOnce()
	wantAttrs := map[string]string{
		"fndeck.user_id":      "1001",
		"fndeck.workspace_id": "42",
		"fndeck.app_id":       "9009",
		"fndeck.workspace":    "admin",
		"fndeck.app":          "demo-app",
	}
	seenAttrs := make(map[string]string)
	for _, attr := range gotLogAttrs {
		entry, _ := attr.(map[string]any)
		key, _ := entry["key"].(string)
		val, _ := entry["value"].(map[string]any)
		if s, ok := val["stringValue"].(string); ok {
			seenAttrs[key] = s
		} else if i, ok := val["intValue"].(string); ok {
			seenAttrs[key] = i
		}
	}
	for key, want := range wantAttrs {
		if seenAttrs[key] != want {
			t.Fatalf("网关日志缺少归属属性 %s: want=%q seen=%q attrs=%+v", key, want, seenAttrs[key], gotLogAttrs)
		}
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
	// 独立 StreamName 字段应只作用于日志上报，并覆盖历史 Headers 中的同名项；指标上报不携带该请求头。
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

	recordGatewayRequestRedis(minUnix, "ws-cluster", "app-alpha", 200, 15.0)
	recordGatewayRequestRedis(minUnix, "ws-cluster", "app-alpha", 502, 85.0)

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
