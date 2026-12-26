package tunnel

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
)

func TestUDPDatagramFrameCodec(t *testing.T) {
	raw := EncodeUDPDatagramFrame(42, 7777, 10086, []byte("kcp-sync-packet"))
	appID, cPort, sessID, payload, ok := DecodeUDPDatagramFrame(raw)
	if !ok || appID != 42 || cPort != 7777 || sessID != 10086 || string(payload) != "kcp-sync-packet" {
		t.Fatalf("UDP 帧编解码不一致: ok=%v app=%d port=%d sess=%d payload=%q", ok, appID, cPort, sessID, string(payload))
	}
	if _, _, _, _, bad := DecodeUDPDatagramFrame([]byte{1, 2, 3}); bad {
		t.Fatalf("短于 16 字节的畸形帧不应解码成功")
	}
}

type mockUDPResolver struct {
	target string
}

func (m *mockUDPResolver) ResolveLocalUDPTarget(_ context.Context, _ int64, _ int) (string, error) {
	return m.target, nil
}

func TestQuicUDPTunnelEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 1. 启动本地模拟 KCP/UDP 容器回声服务
	echoPC, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("启动本地 UDP 回声服务失败: %v", err)
	}
	defer echoPC.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, rErr := echoPC.ReadFrom(buf)
			if rErr != nil {
				return
			}
			reply := append([]byte("pong:"), buf[:n]...)
			_, _ = echoPC.WriteTo(reply, addr)
		}
	}()

	// 2. 启动边缘网关 QUIC Datagram UDP 隧道服务端
	replyCh := make(chan string, 1)
	srv := NewQuicUDPServer("127.0.0.1:0", func(nodeUID, token string) bool {
		return nodeUID == "node-udp-1" && token == "secret-tok"
	})
	srv.SetReplySink(func(nodeUID string, appID int64, cPort uint16, sessID uint32, payload []byte) {
		if nodeUID == "node-udp-1" && appID == 99 && cPort == 7777 && sessID == 7 {
			replyCh <- string(payload)
		}
	})
	quicAddr, err := srv.Start(ctx)
	if err != nil {
		t.Fatalf("启动 QUIC UDP 服务端失败: %v", err)
	}

	// 3. 启动 Agent 侧 QUIC UDP 客户端连接
	go func() {
		_ = RunQuicUDPClient(ctx, quicAddr, "node-udp-1", "secret-tok", &mockUDPResolver{target: echoPC.LocalAddr().String()})
	}()

	deadline := time.Now().Add(4 * time.Second)
	for !srv.HasNode("node-udp-1") && time.Now().Before(deadline) {
		time.Sleep(30 * time.Millisecond)
	}
	if !srv.HasNode("node-udp-1") {
		t.Fatalf("等待 Agent QUIC UDP 隧道认证上线超时")
	}

	if err = srv.SendToNode("node-udp-1", 99, 7777, 7, []byte("hello-kcp")); err != nil {
		t.Fatalf("下发 QUIC UDP 报文失败: %v", err)
	}
	select {
	case got := <-replyCh:
		if got != "pong:hello-kcp" {
			t.Fatalf("QUIC UDP 回包不匹配: got=%q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("等待 QUIC UDP 回包超时")
	}
}

func TestMultiLaneYamuxPoolAttachAndFailover(t *testing.T) {
	hub := NewHub()
	makeLane := func() (*yamux.Session, *yamux.Session) {
		c1, c2 := net.Pipe()
		srv, err := yamux.Server(c1, NewYamuxConfig())
		if err != nil {
			t.Fatal(err)
		}
		cli, err := yamux.Client(c2, NewYamuxConfig())
		if err != nil {
			t.Fatal(err)
		}
		return srv, cli
	}

	s1, c1 := makeLane()
	defer s1.Close()
	defer c1.Close()
	s2, c2 := makeLane()
	defer s2.Close()
	defer c2.Close()

	go hub.AttachExternalSession("node-pool-1", "10.0.0.1", c1)
	go hub.AttachExternalSession("node-pool-1", "10.0.0.1", c2)

	deadline := time.Now().Add(2 * time.Second)
	for hub.LocalSessionLaneCount("node-pool-1") != 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := hub.LocalSessionLaneCount("node-pool-1"); got != 2 {
		t.Fatalf("期望节点挂载 2 条并行数据隧道，实际 %d", got)
	}

	// 关闭其中 1 条 lane，节点仍应保持在线且剩余 1 条活跃通道
	_ = c1.Close()
	_ = s1.Close()
	deadline = time.Now().Add(2 * time.Second)
	for hub.LocalSessionLaneCount("node-pool-1") != 1 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !hub.HasLocalSession("node-pool-1") || hub.LocalSessionLaneCount("node-pool-1") != 1 {
		t.Fatalf("单条通道断开后节点应保持在线且剩余 1 条通道，实际 online=%v lanes=%d",
			hub.HasLocalSession("node-pool-1"), hub.LocalSessionLaneCount("node-pool-1"))
	}
}
