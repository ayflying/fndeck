package agentdata

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	v1 "github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestAgentDataProxyRoutingAuthGuardAndUsage(t *testing.T) {
	hubHitCount := 0
	var lastHubPath string
	fakeHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hubHitCount++
		lastHubPath = r.URL.Path
		_ = writeAPIJSON(w, http.StatusOK, apiEnvelope{
			Code: 0,
			Data: map[string]any{"from_hub": true, "path": r.URL.Path},
		})
	}))
	defer fakeHub.Close()

	srv := New(Config{
		ListenAddr:  "127.0.0.1:0",
		FallbackHub: fakeHub.URL,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("启动本地数据代理失败: %v", err)
	}
	defer func() { _ = srv.Stop(context.Background()) }()
	if srv.Port() <= 0 {
		t.Fatalf("预期监听端口 > 0，实际=%d", srv.Port())
	}

	// 1. /health 探活
	hRec := httptest.NewRecorder()
	srv.ServeHTTP(hRec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if hRec.Code != http.StatusOK {
		t.Fatalf("/health 应返回 200，实际=%d", hRec.Code)
	}

	token := "fndat_test_secret_token"
	// 2. 缺少 Authorization 头应直接返回 401，不透传 Hub
	noAuthRec := httptest.NewRecorder()
	srv.ServeHTTP(noAuthRec, httptest.NewRequest(http.MethodGet, "/data/v1/kv/room:1", nil))
	if noAuthRec.Code != http.StatusUnauthorized || hubHitCount != 0 {
		t.Fatalf("缺少令牌应返回 401 且不透传 Hub，status=%d hubHitCount=%d", noAuthRec.Code, hubHitCount)
	}

	// 3. 未命中本地快照但携带令牌时，平滑透传回 Hub
	missReq := httptest.NewRequest(http.MethodGet, "/data/v1/kv/room:1", nil)
	missReq.Header.Set("Authorization", "Bearer "+token)
	missRec := httptest.NewRecorder()
	srv.ServeHTTP(missRec, missReq)
	if missRec.Code != http.StatusOK || hubHitCount != 1 || lastHubPath != "/data/v1/kv/room:1" {
		t.Fatalf("未命中快照应平滑透传回 Hub，status=%d hubHitCount=%d path=%q", missRec.Code, hubHitCount, lastHubPath)
	}

	// 4. /data/v1/endpoints 与 /data/v1/files 始终透明透传 Hub
	epReq := httptest.NewRequest(http.MethodGet, "/data/v1/endpoints", nil)
	epReq.Header.Set("Authorization", "Bearer "+token)
	epRec := httptest.NewRecorder()
	srv.ServeHTTP(epRec, epReq)
	if epRec.Code != http.StatusOK || hubHitCount != 2 || lastHubPath != "/data/v1/endpoints" {
		t.Fatalf("/data/v1/endpoints 应透传 Hub，status=%d hubHitCount=%d", epRec.Code, hubHitCount)
	}

	// 5. 同步迁移冻结快照（503）与欠费快照（402）
	_ = srv.HandleSyncDataProxy(ctx, tunnel.DataProxySnapshot{
		Version:   1,
		HubAPIURL: fakeHub.URL,
		Apps: []tunnel.DataProxyAppEntry{
			{
				AppID:         101,
				WorkspaceID:   1,
				DataTokenHash: sha256Hex(token),
				RedisDSN:      "redis://127.0.0.1:6379/0",
				DataFrozen:    true,
			},
		},
	})
	frzReq := httptest.NewRequest(http.MethodGet, "/data/v1/kv/room:1", nil)
	frzReq.Header.Set("Authorization", "Bearer "+token)
	frzRec := httptest.NewRecorder()
	srv.ServeHTTP(frzRec, frzReq)
	if frzRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("迁移冻结窗口应返回 503，实际=%d", frzRec.Code)
	}

	_ = srv.HandleSyncDataProxy(ctx, tunnel.DataProxySnapshot{
		Version:   2,
		HubAPIURL: fakeHub.URL,
		Apps: []tunnel.DataProxyAppEntry{
			{
				AppID:          101,
				WorkspaceID:    1,
				DataTokenHash:  sha256Hex(token),
				RedisDSN:       "redis://127.0.0.1:6379/0",
				BlockedStatus:  http.StatusPaymentRequired,
				BlockedMessage: "账户已欠费",
			},
		},
	})
	blkReq := httptest.NewRequest(http.MethodPost, "/data/v1/sql", bytes.NewBufferString(`{"sql":"SELECT 1"}`))
	blkReq.Header.Set("Authorization", "Bearer "+token)
	blkRec := httptest.NewRecorder()
	srv.ServeHTTP(blkRec, blkReq)
	if blkRec.Code != http.StatusPaymentRequired {
		t.Fatalf("欠费状态应返回 402，实际=%d", blkRec.Code)
	}

	// 6. 验证用量累计、心跳取出与失败无损回滚
	srv.recordUsage(101, 3, 2)
	srv.recordUsage(101, 4, 1)
	hbInfo := srv.CollectDataProxyHeartbeat()
	if hbInfo.HTTPPort <= 0 || len(hbInfo.Deltas) != 1 || hbInfo.Deltas[0].AppID != 101 || hbInfo.Deltas[0].RU != 7 || hbInfo.Deltas[0].WU != 3 {
		t.Fatalf("心跳增量收集异常: info=%+v", hbInfo)
	}
	emptyInfo := srv.CollectDataProxyHeartbeat()
	if len(emptyInfo.Deltas) != 0 {
		t.Fatalf("取出后内存桶应已清零，实际=%+v", emptyInfo.Deltas)
	}
	srv.RestoreDataUsageDeltas(hbInfo.Deltas)
	restoredInfo := srv.CollectDataProxyHeartbeat()
	if len(restoredInfo.Deltas) != 1 || restoredInfo.Deltas[0].RU != 7 || restoredInfo.Deltas[0].WU != 3 {
		t.Fatalf("失败回滚恢复增量异常: got=%+v", restoredInfo.Deltas)
	}

	// 7. 辅助函数单测
	if got := DeriveHubHTTPBaseURL("wss://fn.example.com/agent/connect"); got != "https://fn.example.com" {
		t.Fatalf("DeriveHubHTTPBaseURL(wss) 异常: %q", got)
	}
	if got := DeriveHubHTTPBaseURL("ws://10.7.0.1:8000/agent/connect"); got != "http://10.7.0.1:8000" {
		t.Fatalf("DeriveHubHTTPBaseURL(ws) 异常: %q", got)
	}
	if !isReadSQL("  -- comment\nSELECT * FROM todos") || isReadSQL("INSERT INTO todos VALUES (1)") {
		t.Fatalf("isReadSQL 判定异常")
	}

	// 8. 可选真实 Redis 端到端验证（配置了 FNDECK_TEST_REDIS_URL 时自动执行）
	if testRedisURL := strings.TrimSpace(os.Getenv("FNDECK_TEST_REDIS_URL")); testRedisURL != "" {
		_ = srv.HandleSyncDataProxy(ctx, tunnel.DataProxySnapshot{
			Version:   3,
			HubAPIURL: fakeHub.URL,
			Apps: []tunnel.DataProxyAppEntry{
				{
					AppID:         101,
					WorkspaceID:   1,
					DataTokenHash: sha256Hex(token),
					RedisMode:     "standalone",
					RedisDSN:      testRedisURL,
				},
			},
		})
		prevHubHits := hubHitCount
		putReq := httptest.NewRequest(http.MethodPut, "/data/v1/kv/agent-proxy-test", bytes.NewBufferString(`{"value":{"ok":true},"ttl_seconds":30}`))
		putReq.Header.Set("Authorization", "Bearer "+token)
		putRec := httptest.NewRecorder()
		srv.ServeHTTP(putRec, putReq)
		if putRec.Code != http.StatusOK || hubHitCount != prevHubHits {
			t.Fatalf("本地代理写 Redis KV 失败或穿透 Hub: status=%d body=%s", putRec.Code, putRec.Body.String())
		}
		var putEnv struct {
			Code int         `json:"code"`
			Data v1.KVPutRes `json:"data"`
		}
		_ = json.Unmarshal(putRec.Body.Bytes(), &putEnv)
		if putEnv.Code != 0 || putEnv.Data.Item.Version < 1 {
			t.Fatalf("PUT KV 返回异常: %+v", putEnv)
		}
	}
}
