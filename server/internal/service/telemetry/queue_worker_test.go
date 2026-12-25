package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

func TestQueuedLogChunkingBackoffAndPriorityOverflow(t *testing.T) {
	t.Setenv("FNDECK_REDIS_URL", "")
	redisclient.Reset()
	t.Cleanup(redisclient.Reset)

	var failMode atomic.Bool
	failMode.Store(true)
	var batchCalls atomic.Int32
	var receivedRecords atomic.Int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		batchCalls.Add(1)
		if failMode.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("downstream busy"))
			return
		}
		var body map[string]any
		if err := decodeRequestJSON(r, &body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		rl, _ := body["resourceLogs"].([]any)
		if len(rl) > 0 {
			m0, _ := rl[0].(map[string]any)
			sl, _ := m0["scopeLogs"].([]any)
			if len(sl) > 0 {
				s0, _ := sl[0].(map[string]any)
				recs, _ := s0["logRecords"].([]any)
				receivedRecords.Add(int64(len(recs)))
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	mgr := &Manager{httpClient: srv.Client()}
	mgr.Configure(OTLPConfig{
		Enabled:    true,
		EnableLogs: true,
		Endpoint:   srv.URL + "/api/default",
	})

	// 1. 批量入队 600 条边缘日志，验证分片（250 + 250 + 100 = 3 批）与失败回放退避
	items := make([]EdgeLogItem, 0, 600)
	for i := 0; i < 600; i++ {
		items = append(items, EdgeLogItem{
			TsNano:    time.Now().UnixNano(),
			AppID:     1,
			Workspace: "ws",
			App:       "demo",
			Method:    "GET",
			Path:      "/ping",
			Status:    200,
			LatencyMs: 5.5,
		})
	}
	accepted, dropped := mgr.IngestEdgeLogs(items)
	if accepted != 600 || dropped != 0 {
		t.Fatalf("期望接收 600 条日志，实际 accepted=%d dropped=%d", accepted, dropped)
	}

	// 下游故障时首次发送失败，应将 600 条完整回放进队列并进入退避期
	mgr.flushLogsStep(context.Background(), false)
	st := mgr.QueueStats()
	if st.PendingLogs != 600 || st.ConsecutiveFailures != 1 || st.BackoffUntil == "" {
		t.Fatalf("下游故障后未正确回放并退避: %+v", st)
	}

	// 退避期内常规 flushLogsStep 应跳过不发请求
	callsBefore := batchCalls.Load()
	mgr.flushLogsStep(context.Background(), false)
	if batchCalls.Load() != callsBefore {
		t.Fatalf("退避期内不应继续冲击下游")
	}

	// 恢复下游后强制刷写，应按 250 条分片共发 3 批并清空队列与退避状态
	failMode.Store(false)
	mgr.flushLogsStep(context.Background(), true)
	st = mgr.QueueStats()
	if st.PendingLogs != 0 || st.ConsecutiveFailures != 0 || receivedRecords.Load() != 600 {
		t.Fatalf("下游恢复后分片刷写异常: stats=%+v received=%d", st, receivedRecords.Load())
	}

	// 2. 队列打满时验证异常 500 日志优先挤掉 200 正常日志，不丢失错误告警
	mgr.mu.Lock()
	mgr.logQueue = make([]pendingLog, maxPendingLogQueue)
	for i := range mgr.logQueue {
		mgr.logQueue[i] = pendingLog{status: 200, path: "/ok"}
	}
	mgr.enqueueLogLocked(pendingLog{status: 500, path: "/boom"})
	found500 := false
	for i := 0; i < 10; i++ {
		if mgr.logQueue[i].status == 500 && mgr.logQueue[i].path == "/boom" {
			found500 = true
			break
		}
	}
	mgr.mu.Unlock()
	if !found500 {
		t.Fatalf("队列满载时未优先保留 500 异常日志")
	}

	// 3. 验证边缘分钟预聚合统计合并
	mgr.IngestEdgeMinuteStats([]EdgeMinuteBucket{
		{
			MinuteUnix: time.Now().Truncate(time.Minute).Unix(),
			Workspace:  "ws",
			App:        "demo",
			Requests:   500,
			Errors:     7,
			SumMs:      4200,
			Latencies:  []float64{5.0, 12.0, 25.0},
		},
	})
	snap := mgr.Snapshot(15)
	if snap.TotalRequests != 500 || snap.TotalErrors != 7 {
		t.Fatalf("边缘分钟预聚合统计合并异常: %+v", snap)
	}
}
