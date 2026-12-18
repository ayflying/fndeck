package telemetry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestTelemetrySnapshotAndOTLPProbe(t *testing.T) {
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
