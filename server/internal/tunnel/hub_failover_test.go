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

	connectedCh := make(chan string, 4)
	var firstHub atomic.Value

	makeHub := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

			isFirst := firstHub.CompareAndSwap(nil, name)
			select {
			case connectedCh <- name:
			default:
			}

			for {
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
					_ = st.Close()
					if isFirst {
						// 首个胜出 Hub 完成首次心跳与列表下发后主动断开，验证 Agent 自动故障转移到另一台 Hub
						time.Sleep(120 * time.Millisecond)
						return
					}
					continue
				}
				_ = st.Close()
			}
		}))
	}

	hubA := makeHub("hub-a")
	defer hubA.Close()
	hubB := makeHub("hub-b")
	defer hubB.Close()

	hubAWS := "ws" + strings.TrimPrefix(hubA.URL, "http") + "/agent/connect"
	hubBWS := "ws" + strings.TrimPrefix(hubB.URL, "http") + "/agent/connect"

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var seenHubs atomic.Int32
	var lastActive atomic.Value
	switchedCh := make(chan string, 4)
	client := &AgentClient{
		HubWSURL:   hubAWS + "," + hubBWS,
		NodeUID:    "node-failover-test",
		AgentToken: "test-token",
		OnHubConnected: func(activeWSURL string) {
			prev, _ := lastActive.Swap(activeWSURL).(string)
			if prev != activeWSURL {
				seenHubs.Add(1)
				select {
				case switchedCh <- activeWSURL:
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

	var firstName string
	select {
	case firstName = <-connectedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("等待 Agent 并发竞速连上首个 Hub 超时")
	}

	// 等首次心跳完成后关闭首个胜出 Hub，强迫 Agent 切到另一台备用 Hub
	time.Sleep(250 * time.Millisecond)
	if firstName == "hub-a" {
		hubA.Close()
	} else {
		hubB.Close()
	}

	// 等待切到另一台 Hub
	deadline := time.After(3 * time.Second)
	for {
		select {
		case nextName := <-connectedCh:
			if nextName != firstName {
				goto failoverOK
			}
		case <-deadline:
			t.Fatalf("首个 Hub(%s) 掉线后 Agent 未在 3 秒内自动故障转移至备用 Hub", firstName)
		}
	}

failoverOK:
	// 等待 OnHubConnected 回调确认已切到两台不同 Hub
	deadline2 := time.After(2 * time.Second)
	for seenHubs.Load() < 2 {
		select {
		case <-switchedCh:
		case <-deadline2:
			t.Fatalf("OnHubConnected 回调未记录切换到备用 Hub，当前计数=%d", seenHubs.Load())
		}
	}

	// 验证心跳下发的动态 Peer 已并入候选池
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

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("AgentClient 未按 ctx 取消退出")
	}
}
