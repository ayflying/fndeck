package tunnel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"
)

func TestParseHubWSURLsAndDerivePeerWSURL(t *testing.T) {
	got := ParseHubWSURLs("ws://10.7.122.184:18000/agent/connect, https://hub2.example.com , http://10.7.204.166:18001, ws://10.7.122.184:18000/agent/connect", "/agent/connect")
	want := []string{
		"ws://10.7.122.184:18000/agent/connect",
		"wss://hub2.example.com/agent/connect",
		"ws://10.7.204.166:18001/agent/connect",
	}
	if len(got) != len(want) {
		t.Fatalf("ParseHubWSURLs len=%d, want %d (%v)", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ParseHubWSURLs[%d]=%q, want %q", i, got[i], want[i])
		}
	}

	if peer := DerivePeerWSURL("http://hub:8000", "/agent/connect"); peer != "" {
		t.Fatalf("应过滤仅容器内有效的 hub 别名，实际得到 %q", peer)
	}
	if peer := DerivePeerWSURL("http://127.0.0.1:18000", "/agent/connect"); peer != "" {
		t.Fatalf("应过滤回环地址 127.0.0.1，实际得到 %q", peer)
	}
	if peer := DerivePeerWSURL("http://10.7.204.166:18001", "/gateway/connect"); peer != "ws://10.7.204.166:18001/gateway/connect" {
		t.Fatalf("DerivePeerWSURL 转换异常: %q", peer)
	}
}

func TestHubEndpointPoolFailoverRotation(t *testing.T) {
	pool := NewHubEndpointPool("ws://10.7.122.184:18000/agent/connect", "/agent/connect")
	if cur := pool.NextTarget(); cur != "ws://10.7.122.184:18000/agent/connect" {
		t.Fatalf("初始目标异常: %q", cur)
	}
	changed, total := pool.UpdateDiscovered([]string{
		"http://10.7.122.184:18000",
		"http://10.7.204.166:18001",
		"http://127.0.0.1:18000",
	})
	if !changed || total != 2 {
		t.Fatalf("UpdateDiscovered 异常: changed=%v total=%d", changed, total)
	}

	// 首次故障：应触发快速故障转移切到备用 Hub
	fast, next, n := pool.MarkFailure()
	if !fast || n != 2 || next != "ws://10.7.204.166:18001/agent/connect" {
		t.Fatalf("第 1 次失败未快速切换到备用 Hub: fast=%v next=%q total=%d", fast, next, n)
	}

	// 备用 Hub 也失败：本轮尝试完应退出 fastRetry 进入指数退避，并回到第一个目标
	fast, next, n = pool.MarkFailure()
	if fast || n != 2 || next != "ws://10.7.122.184:18000/agent/connect" {
		t.Fatalf("整轮失败后应进入指数退避: fast=%v next=%q total=%d", fast, next, n)
	}
}

func TestAgentClientAutoFailoverOnHubDisconnect(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

	var hub2Connected atomic.Bool
	hub2Ready := make(chan struct{}, 1)
	hub2Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		sess, err := yamux.Client(WrapWebSocketConn(ws), NewYamuxConfig())
		if err != nil {
			return
		}
		defer sess.Close()
		if hub2Connected.CompareAndSwap(false, true) {
			hub2Ready <- struct{}{}
		}
		// 接受心跳并保持连接直至测试取消
		for {
			st, aErr := sess.AcceptStream()
			if aErr != nil {
				return
			}
			env, rErr := ReadControlEnvelope(st)
			if rErr == nil && env.Command == CmdHeartbeat {
				_ = WriteControlResponseEnvelope(st, ControlEnvelope{
					ReqID:   env.ReqID,
					Command: CmdHeartbeat,
				}, false)
			}
			_ = st.Close()
		}
	}))
	defer hub2Srv.Close()

	// 将 hub2Srv 地址转成跨机非回环兼容形式：httptest.Server 默认绑定 127.0.0.1，
	// 因此通过测试专用端口构造两个地址：hub1 作为初始地址，同时在测试中直接配置 hub1 + hub2 验证自动故障转移，
	// 并额外验证心跳回执携带 HubPeers 的解析流程。
	hub1Done := make(chan struct{})
	hub1Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		sess, err := yamux.Client(WrapWebSocketConn(ws), NewYamuxConfig())
		if err != nil {
			return
		}
		defer sess.Close()

		// 接收首次心跳并下发包含远端 Peer 的 HeartbeatReply 后主动断开模拟 Hub-1 掉线
		st, aErr := sess.AcceptStream()
		if aErr != nil {
			return
		}
		env, rErr := ReadControlEnvelope(st)
		if rErr == nil && env.Command == CmdHeartbeat {
			payload, _ := json.Marshal(HeartbeatReply{
				HubPeers: []string{"http://10.7.204.166:18001"},
			})
			_ = WriteControlResponseEnvelope(st, ControlEnvelope{
				ReqID:   env.ReqID,
				Command: CmdHeartbeat,
				Payload: payload,
			}, false)
		}
		_ = st.Close()
		time.Sleep(150 * time.Millisecond)
		close(hub1Done)
	}))
	defer hub1Srv.Close()

	hub1WS := "ws" + strings.TrimPrefix(hub1Srv.URL, "http") + "/agent/connect"
	hub2WS := "ws" + strings.TrimPrefix(hub2Srv.URL, "http") + "/agent/connect"

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	switchedToHub2 := make(chan struct{}, 1)
	client := &AgentClient{
		HubWSURL:   hub1WS + "," + hub2WS,
		NodeUID:    "node-failover-test",
		AgentToken: "test-token",
		OnHubConnected: func(activeWSURL string) {
			if activeWSURL == hub2WS {
				select {
				case switchedToHub2 <- struct{}{}:
				default:
				}
			}
		},
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = client.RunForever(ctx)
	}()

	select {
	case <-hub1Done:
		hub1Srv.Close()
	case <-time.After(3 * time.Second):
		t.Fatal("等待 Agent 首次连上 Hub-1 并完成心跳超时")
	}

	select {
	case <-hub2Ready:
	case <-time.After(3 * time.Second):
		t.Fatal("Hub-1 掉线后 Agent 未在 3 秒内自动故障转移至 Hub-2")
	}

	// 验证动态下发的 Peer 已并入候选池，且 OnHubConnected 已通知切换为 Hub-2
	cands := client.ensureHubPool().Candidates()
	foundDynamic := false
	for _, u := range cands {
		if u == "ws://10.7.204.166:18001/agent/connect" {
			foundDynamic = true
		}
	}
	if !foundDynamic {
		t.Fatalf("心跳下发的动态 Hub Peer 未并入候选池: %v", cands)
	}
	select {
	case <-switchedToHub2:
	case <-time.After(2 * time.Second):
		t.Fatal("OnHubConnected 回调未收到切换至 Hub-2 的通知")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("AgentClient 未按 ctx 取消退出")
	}
}
