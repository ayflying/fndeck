package edgegateway

import (
	"bufio"
	"context"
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

func TestEdgeGatewayWebSocketHijackAndL4TCPUDP(t *testing.T) {
	secguard.ResetLocalStateForTest()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	// 1. 构建纯内存快照与模拟 Agent 并行数据隧道 + QUIC UDP 隧道
	store := NewStore("", "", 8)
	agentHub := tunnel.NewHub()

	// 启动模拟本地 UDP/KCP 游戏容器
	udpEcho, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udpEcho.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, rErr := udpEcho.ReadFrom(buf)
			if rErr != nil {
				return
			}
			_, _ = udpEcho.WriteTo(append([]byte("kcp-ok:"), buf[:n]...), addr)
		}
	}()

	// 启动 QUIC Datagram 服务端与 Agent 客户端
	quicSrv := tunnel.NewQuicUDPServer("127.0.0.1:0", func(nodeUID, tok string) bool {
		return nodeUID == "node-l4" && tok == "tok-l4"
	})
	quicAddr, err := quicSrv.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = tunnel.RunQuicUDPClient(ctx, quicAddr, "node-l4", "tok-l4", testUDPTarget(udpEcho.LocalAddr().String()))
	}()

	// 挂接模拟 Agent yamux 隧道，分别处理 HTTP/WS Upgrade 与裸 TCP 流量
	p1, p2 := net.Pipe()
	agentSess, _ := yamux.Server(p1, tunnel.NewYamuxConfig())
	gwSess, _ := yamux.Client(p2, tunnel.NewYamuxConfig())
	defer agentSess.Close()
	defer gwSess.Close()
	go agentHub.AttachExternalSession("node-l4", "127.0.0.1", gwSess)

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
				line, _ := br.ReadBytes('\n')
				if strings.Contains(string(line), `"protocol":"tcp"`) {
					// 模拟裸 TCP 游戏服回声
					buf := make([]byte, 256)
					n, _ := br.Read(buf)
					_, _ = stream.Write(append([]byte("tcp-ok:"), buf[:n]...))
					return
				}
				// 模拟 WebSocket 101 握手并原样回显一帧数据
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

	// 选 2 个空闲端口给 L4 TCP 与 UDP 测试
	tcpFreeLn, _ := net.Listen("tcp", "127.0.0.1:0")
	pubTCPPort := tcpFreeLn.Addr().(*net.TCPAddr).Port
	_ = tcpFreeLn.Close()
	udpFreePC, _ := net.ListenPacket("udp", "127.0.0.1:0")
	pubUDPPort := udpFreePC.LocalAddr().(*net.UDPAddr).Port
	_ = udpFreePC.Close()
	minP, maxP := pubTCPPort, pubUDPPort
	if minP > maxP {
		minP, maxP = maxP, minP
	}

	srvHandler := NewServer("gw-l4-test", store, agentHub, nil, nil)
	l4Mgr := NewL4ProxyManager(ctx, fmt.Sprintf("%d-%d", minP, maxP), store, agentHub, quicSrv, srvHandler.Selector(), srvHandler.AddLongConns)
	defer l4Mgr.CloseAll()
	store.SetSnapshotCallback(l4Mgr.SyncFromSnapshot)

	store.ApplySnapshot(&tunnel.EdgeSnapshot{
		Version:    1,
		BaseDomain: "fn.test.local",
		Nodes: map[string]tunnel.EdgeNodeInfo{
			"node-l4": {NodeID: 1, NodeUID: "node-l4", DriverType: consts.DriverDocker, Status: "online"},
		},
		Apps: []tunnel.EdgeAppRoute{
			{
				AppID:           700,
				WorkspaceSlug:   "game",
				AppSlug:         "arena",
				AssignedNodeUID: "node-l4",
				ActiveReleaseID: 1,
				AuthMode:        consts.AppAuthPublic,
				Status:          consts.AppStatusRunning,
				Backends:        []tunnel.EdgeAppBackend{{NodeUID: "node-l4", Weight: 100}},
				L4Ports: []tunnel.EdgeAppL4Port{
					{ID: 1, Protocol: consts.ProtocolTCP, ContainerPort: 9001, PublicPort: pubTCPPort, Enabled: true},
					{ID: 2, Protocol: consts.ProtocolUDP, ContainerPort: 7777, PublicPort: pubUDPPort, Enabled: true},
				},
			},
		},
	})

	waitUntil(t, 4*time.Second, "QUIC 与 L4 监听就绪", func() bool {
		return quicSrv.HasNode("node-l4") && agentHub.HasLocalSession("node-l4")
	})
	time.Sleep(150 * time.Millisecond)

	// 验证 1：L4 裸 TCP 零 HTTP 栈透传
	tcpConn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", pubTCPPort), 2*time.Second)
	if err != nil {
		t.Fatalf("连接 L4 TCP 端口失败: %v", err)
	}
	_, _ = tcpConn.Write([]byte("ping"))
	_ = tcpConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 64)
	n, err := tcpConn.Read(buf)
	_ = tcpConn.Close()
	if err != nil || string(buf[:n]) != "tcp-ok:ping" {
		t.Fatalf("L4 TCP 透传结果异常: err=%v got=%q", err, string(buf[:n]))
	}

	// 验证 2：L4 UDP(KCP) 经 QUIC Datagram 零队头阻塞透传
	uConn, err := net.DialTimeout("udp", fmt.Sprintf("127.0.0.1:%d", pubUDPPort), 2*time.Second)
	if err != nil {
		t.Fatalf("连接 L4 UDP 端口失败: %v", err)
	}
	_, _ = uConn.Write([]byte("frame1"))
	_ = uConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	un, err := uConn.Read(buf)
	_ = uConn.Close()
	if err != nil || string(buf[:un]) != "kcp-ok:frame1" {
		t.Fatalf("L4 UDP/QUIC 透传结果异常: err=%v got=%q", err, string(buf[:un]))
	}

	// 验证 3：WebSocket Hijack 原生零拷贝直通（确认绕过 ReverseProxy 正常完成 101 升级与消息收发）
	wsServer := httptest.NewServer(srvHandler)
	defer wsServer.Close()
	wsURL := "ws" + strings.TrimPrefix(wsServer.URL, "http") + "/room"
	hdr := http.Header{}
	hdr.Set("Host", "arena-game.fn.test.local")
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

type testUDPTarget string

func (u testUDPTarget) ResolveLocalUDPTarget(_ context.Context, _ int64, _ int) (string, error) {
	return string(u), nil
}
