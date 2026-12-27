package edgegateway

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func TestBackendSelectorStrategiesAndStickyHash(t *testing.T) {
	sel := NewBackendSelector()
	route := &tunnel.EdgeAppRoute{
		AppID:           501,
		AssignedNodeUID: "node-a",
		Backends: []tunnel.EdgeAppBackend{
			{NodeUID: "node-a", Weight: 100, ActiveConns: 20},
			{NodeUID: "node-b", Weight: 100, ActiveConns: 3},
			{NodeUID: "node-c", Weight: 100, ActiveConns: 10, Draining: true},
		},
	}

	// 1. least_conn 应跳过 draining 节点并选择连接数最少的 node-b
	route.RoutingStrategy = consts.RoutingLeastConn
	got, _ := sel.SelectBackend(route, httptest.NewRequest(http.MethodGet, "http://a.test/", nil), "1.2.3.4", nil)
	if got != "node-b" {
		t.Fatalf("least_conn 应选中 node-b，实际 %q", got)
	}

	// 2. consistent_hash 按 query:room_id 应将同一房间 100% 稳定路由到同一节点
	route.RoutingStrategy = consts.RoutingConsistentHash
	route.StickyKey = "query:room_id"
	reqRoom888 := httptest.NewRequest(http.MethodGet, "http://a.test/ws?room_id=888", nil)
	firstPick, _ := sel.SelectBackend(route, reqRoom888, "1.1.1.1", nil)
	for i := 0; i < 10; i++ {
		pick, _ := sel.SelectBackend(route, reqRoom888, fmt.Sprintf("2.2.2.%d", i), nil)
		if pick != firstPick {
			t.Fatalf("同一 room_id=888 必须始终路由至同一后端 %q，实际漂移到 %q", firstPick, pick)
		}
	}

	// 3. round_robin 应在健康节点（node-a、node-b）间轮换
	route.RoutingStrategy = consts.RoutingRoundRobin
	r1, _ := sel.SelectBackend(route, nil, "", nil)
	r2, _ := sel.SelectBackend(route, nil, "", nil)
	if r1 == r2 {
		t.Fatalf("round_robin 应在多个健康后端间轮换，实际连续两次为 %q", r1)
	}
}

func TestEdgeGatewayWebSocketHijackZeroCopy(t *testing.T) {
	secguard.ResetLocalStateForTest()

	store := NewStore("", "", 8)
	agentHub := tunnel.NewHub()

	p1, p2 := net.Pipe()
	agentSess, _ := yamux.Server(p1, tunnel.NewYamuxConfig())
	gwSess, _ := yamux.Client(p2, tunnel.NewYamuxConfig())
	defer agentSess.Close()
	defer gwSess.Close()
	go agentHub.AttachExternalSession("node-ws", "127.0.0.1", gwSess)

	go func() {
		for {
			st, aErr := agentSess.AcceptStream()
			if aErr != nil {
				return
			}
			go func(stream *yamux.Stream) {
				defer stream.Close()
				br := bufio.NewReader(stream)
				_, _ = br.ReadByte() // StreamTypeProxy
				_, _ = br.ReadBytes('\n')
				req, rErr := http.ReadRequest(br)
				if rErr != nil {
					return
				}
				_ = req
				_, _ = io.WriteString(stream, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: dummy\r\n\r\n")
				_, _ = io.Copy(stream, br)
			}(st)
		}
	}()

	srvHandler := NewServer("gw-ws-test", store, agentHub, nil, nil)
	store.ApplySnapshot(&tunnel.EdgeSnapshot{
		Version:    1,
		BaseDomain: "fn.test.local",
		Nodes: map[string]tunnel.EdgeNodeInfo{
			"node-ws": {NodeID: 1, NodeUID: "node-ws", DriverType: consts.DriverDocker, Status: "online"},
		},
		Apps: []tunnel.EdgeAppRoute{
			{
				AppID:           700,
				WorkspaceSlug:   "game",
				AppSlug:         "arena",
				AssignedNodeUID: "node-ws",
				ActiveReleaseID: 1,
				AuthMode:        consts.AppAuthPublic,
				Status:          consts.AppStatusRunning,
				Backends:        []tunnel.EdgeAppBackend{{NodeUID: "node-ws", Weight: 100}},
			},
		},
	})

	waitUntil(t, 4*time.Second, "Agent 隧道会话就绪", func() bool {
		return agentHub.HasLocalSession("node-ws")
	})

	wsServer := httptest.NewServer(srvHandler)
	defer wsServer.Close()
	wsURL := "ws" + strings.TrimPrefix(wsServer.URL, "http") + "/room"
	rawConn, err := net.DialTimeout("tcp", strings.TrimPrefix(wsServer.URL, "http://"), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer rawConn.Close()
	_, _ = io.WriteString(rawConn, "GET /room HTTP/1.1\r\nHost: arena-game.fn.test.local\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n")
	_ = rawConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	rbr := bufio.NewReader(rawConn)
	resp, err := http.ReadResponse(rbr, &http.Request{Method: http.MethodGet})
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("WebSocket Hijack 期望返回 101，实际 err=%v status=%v (url=%s)", err, resp, wsURL)
	}
	_, _ = io.WriteString(rawConn, "ws-raw-frame")
	echoBuf := make([]byte, 12)
	if _, err = io.ReadFull(rbr, echoBuf); err != nil || string(echoBuf) != "ws-raw-frame" {
		t.Fatalf("WebSocket Hijack 双向透传异常: err=%v got=%q", err, string(echoBuf))
	}
	_ = websocket.DefaultDialer
}
