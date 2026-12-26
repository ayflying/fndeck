package tunnel

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"

	"github.com/ayflying/fndeck/server/internal/service/secguard"
)

type edgeGatewayConn struct {
	uid    string
	wsURL  string
	cancel context.CancelFunc
}

// edgeGatewayPool 管理 Agent 侧按 Hub 下发的 SyncGateways 清单自动建立的多条并行边缘网关数据隧道。
// Agent 永远只需配置 1 个 Hub 地址，边缘网关的扩容、摘流、宕机替换均由 Hub 动态驱动。
type edgeGatewayPool struct {
	mu      sync.Mutex
	rootCtx context.Context
	parent  *AgentClient
	conns   map[string]*edgeGatewayConn
	version int64
}

func newEdgeGatewayPool(ctx context.Context, parent *AgentClient) *edgeGatewayPool {
	return &edgeGatewayPool{
		rootCtx: ctx,
		parent:  parent,
		conns:   make(map[string]*edgeGatewayConn),
	}
}

// Sync 根据 Hub 下发的最新分配清单差量增删边缘网关数据隧道：
// 新增或地址变更的网关立即并发拉起隧道；被移除或排空的网关立即取消并优雅断连。
func (p *edgeGatewayPool) Sync(payload SyncGatewaysPayload) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if payload.Version > 0 && payload.Version < p.version {
		return
	}
	if payload.Version > 0 {
		p.version = payload.Version
	}

	desired := make(map[string]AssignedGateway, len(payload.Gateways))
	for _, gw := range payload.Gateways {
		uid := strings.TrimSpace(gw.GatewayUID)
		wsURL := strings.TrimSpace(gw.AgentWSURL)
		if uid == "" || wsURL == "" {
			continue
		}
		desired[uid] = gw
	}

	// 1. 移除已下线或被排空的旧网关连接
	for uid, cur := range p.conns {
		next, ok := desired[uid]
		if !ok || strings.TrimSpace(next.AgentWSURL) != cur.wsURL {
			cur.cancel()
			delete(p.conns, uid)
			fmt.Printf("[%s] 已按 Hub 调度摘除边缘网关数据隧道：gateway=%s\n",
				time.Now().Format("2006-01-02 15:04:05"), uid)
		}
	}

	// 2. 为新分配的边缘网关拉起独立长连接协程
	for uid, gw := range desired {
		if _, exists := p.conns[uid]; exists {
			continue
		}
		wsURL := strings.TrimSpace(gw.AgentWSURL)
		cCtx, cancel := context.WithCancel(p.rootCtx)
		p.conns[uid] = &edgeGatewayConn{
			uid:    uid,
			wsURL:  wsURL,
			cancel: cancel,
		}
		go p.runGatewayLoop(cCtx, uid, wsURL)
	}
}

// ResetVersion 在 Agent 与 Hub 重新建立控制会话时重置调度版本号，
// 防止 Hub 重启或跨版本切换后发生旧版本号屏蔽新 SyncGateways 指令。
func (p *edgeGatewayPool) ResetVersion() {
	p.mu.Lock()
	p.version = 0
	p.mu.Unlock()
}

// CloseAll 在主控连接终止或 Agent 退出时关闭全部边缘数据隧道。
func (p *edgeGatewayPool) CloseAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for uid, cur := range p.conns {
		cur.cancel()
		delete(p.conns, uid)
	}
}

func (p *edgeGatewayPool) runGatewayLoop(ctx context.Context, gwUID, wsURL string) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		start := time.Now()
		err := p.connectOnce(ctx, gwUID, wsURL)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > 30*time.Second {
			backoff = time.Second
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "[%s] 边缘网关(%s)数据隧道断开：%v（%s 后自动重连）\n",
				time.Now().Format("2006-01-02 15:04:05"), gwUID, err, backoff)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
			if backoff < 30*time.Second {
				backoff *= 2
				if backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
			}
		}
	}
}

func (p *edgeGatewayPool) connectOnce(ctx context.Context, gwUID, wsURL string) error {
	header := http.Header{}
	header.Set("X-Agent-ID", p.parent.NodeUID)
	header.Set("X-Agent-Token", p.parent.AgentToken)
	header.Set("X-Tunnel-Purpose", "edge-data")

	dialer := websocket.Dialer{
		HandshakeTimeout: 15 * time.Second,
	}
	ws, resp, err := dialer.DialContext(ctx, wsURL, header)
	if err != nil {
		if resp != nil {
			snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
			_ = resp.Body.Close()
			return fmt.Errorf("HTTP %d %s: %w", resp.StatusCode, strings.TrimSpace(string(snippet)), err)
		}
		return err
	}

	session, err := yamux.Server(WrapWebSocketConn(ws), NewYamuxConfig())
	if err != nil {
		_ = ws.Close()
		return err
	}
	defer session.Close()

	fmt.Printf("[%s] 已建立边缘网关数据隧道：node=%s -> gateway=%s (%s)\n",
		time.Now().Format("2006-01-02 15:04:05"), p.parent.NodeUID, gwUID, wsURL)

	go func() {
		<-ctx.Done()
		_ = session.Close()
	}()

	for {
		stream, acceptErr := session.AcceptStream()
		if acceptErr != nil {
			return acceptErr
		}
		go p.dispatchDataStream(ctx, stream)
	}
}

func (p *edgeGatewayPool) dispatchDataStream(ctx context.Context, stream *yamux.Stream) {
	defer stream.Close()
	br := bufio.NewReader(stream)
	streamType, err := br.ReadByte()
	if err != nil || streamType != StreamTypeProxy {
		return
	}
	hdr, hdrErr := readProxyHeader(br)
	if hdrErr != nil || p.parent.Handler == nil {
		return
	}
	// Agent 侧全网联防二次拦截：被 Hub 广播清洗的恶意源 IP 在隧道入口直接秒拒，不唤醒休眠容器、不打穿业务进程。
	if rejectBannedProxyStream(stream, hdr.ClientIP) {
		return
	}
	_ = p.parent.Handler.HandleProxyStream(ctx, hdr, stream, br)
}

// rejectBannedProxyStream 检查代理流携带的真实客户端 IP 是否命中全网联防封禁表；命中时直接写回 403 并截断。
func rejectBannedProxyStream(w io.Writer, clientIP string) bool {
	if strings.TrimSpace(clientIP) == "" {
		return false
	}
	if _, banned := secguard.IsIPBannedLocal(clientIP); !banned {
		return false
	}
	const body = `{"code":403,"message":"来源 IP 已被全网联防清洗封禁"}`
	resp := fmt.Sprintf("HTTP/1.1 403 Forbidden\r\nContent-Type: application/json; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
	_, _ = io.WriteString(w, resp)
	return true
}
