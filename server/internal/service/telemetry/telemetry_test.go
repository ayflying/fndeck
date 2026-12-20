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
	mgr.RecordGatewayRequest("admin", "demo-app", "GET", "/hello", 200, 12.5)
	mgr.RecordGatewayRequest("admin", "demo-app", "POST", "/save", 500, 48.0)

	snap := mgr.Snapshot(15)
	if snap.TotalRequests != 2 || snap.TotalErrors != 1 || len(snap.Series) != 15 {
		t.Fatalf("仪表盘快照统计异常: %+v", snap)
	}
	if len(snap.TopApps) != 1 || snap.TopApps[0].App != "demo-app" {
		t.Fatalf("热门应用排行异常: %+v", snap.TopApps)
	}

	var logsHit, metricsHit int32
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
				atomic.AddInt32(&logsHit, 1)
				w.WriteHeader(http.StatusOK)
				return
			}
		case "/api/default/v1/metrics":
			if _, ok := body["resourceMetrics"]; ok {
				atomic.AddInt32(&metricsHit, 1)
				w.WriteHeader(http.StatusOK)
				return
			}
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	detail, err := mgr.SendTestProbe(context.Background(), OTLPConfig{
		Enabled:       true,
		EnableLogs:    true,
		EnableMetrics: true,
		Endpoint:      srv.URL + "/api/default",
		ServiceName:   "fndeck-test",
		Headers:       map[string]string{"Authorization": "Basic dGVzdA=="},
	})
	if err != nil {
		t.Fatalf("OTLP 探针测试失败: %v", err)
	}
	if atomic.LoadInt32(&logsHit) != 1 || atomic.LoadInt32(&metricsHit) != 1 {
		t.Fatalf("期望 logs 与 metrics 各收到 1 次探针，实际 logs=%d metrics=%d detail=%+v", logsHit, metricsHit, detail)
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
