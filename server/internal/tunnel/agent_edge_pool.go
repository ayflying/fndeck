package tunnel

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"

	"github.com/ayflying/fndeck/server/internal/netpool"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
)

const (
	defaultAgentTunnelMinLanes = 1
	defaultAgentTunnelMaxLanes = 4
	maxAgentTunnelLanes        = 16

	// 懒扩通道阈值：空闲时只保活 1 条主通道（省 75% 空闲保活流量）；
	// 当现有通道最高并发流达到 32 时自动按需拉起下一条并行通道，空闲低于 4 条持续 5 分钟自动回收多余通道。
	lazyLaneCheckInterval      = 5 * time.Second
	lazyLaneExpandStreams      = 32
	lazyLaneShrinkTotalStreams = 4
	lazyLaneShrinkIdleDuration = 5 * time.Minute
)

type laneSlot struct {
	lane    int
	cancel  context.CancelFunc
	session *yamux.Session
}

type edgeGatewayConn struct {
	uid      string
	wsURL    string
	wsSig    string
	epPool   *netpool.EndpointPool
	minLanes int
	maxLanes int
	rootCtx  context.Context
	cancel   context.CancelFunc

	mu         sync.Mutex
	lanes      map[int]*laneSlot
	lowLoadAt  time.Time
}

func gatewayCandidateList(gw AssignedGateway) ([]string, string) {
	raw := make([]string, 0, len(gw.AgentWSURLs)+1)
	if u := strings.TrimSpace(gw.AgentWSURL); u != "" {
		raw = append(raw, u)
	}
	raw = append(raw, gw.AgentWSURLs...)
	list := netpool.NormalizeURLs(raw, netpool.SchemeWS, "/agent/connect", false)
	return list, strings.Join(list, ",")
}

func resolveAgentTunnelLaneBounds() (minLanes, maxLanes int) {
	maxLanes = defaultAgentTunnelMaxLanes
	if raw := strings.TrimSpace(os.Getenv("FNDECK_AGENT_TUNNEL_LANES")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 {
			if n > maxAgentTunnelLanes {
				n = maxAgentTunnelLanes
			}
			maxLanes = n
		}
	}
	minLanes = defaultAgentTunnelMinLanes
	if raw := strings.TrimSpace(os.Getenv("FNDECK_AGENT_TUNNEL_MIN_LANES")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 {
			minLanes = n
		}
	}
	if minLanes > maxLanes {
		minLanes = maxLanes
	}
	return minLanes, maxLanes
}

// evaluateLazyLaneAction 按当前已开通道数与并发流数决定按需扩容(+1)、空闲回收(-1)或保持不变(0)。
// 拆为纯函数便于单元测试精确覆盖。
func evaluateLazyLaneAction(openLanes, minLanes, maxLanes, maxLaneStreams, totalStreams int, lowLoadAt *time.Time, now time.Time) int {
	if openLanes < minLanes {
		*lowLoadAt = time.Time{}
		return 1
	}
	if openLanes < maxLanes && maxLaneStreams >= lazyLaneExpandStreams {
		*lowLoadAt = time.Time{}
		return 1
	}
	if openLanes > minLanes && totalStreams <= lazyLaneShrinkTotalStreams {
		if lowLoadAt.IsZero() {
			*lowLoadAt = now
			return 0
		}
		if now.Sub(*lowLoadAt) >= lazyLaneShrinkIdleDuration {
			*lowLoadAt = now
			return -1
		}
		return 0
	}
	*lowLoadAt = time.Time{}
	return 0
}

// edgeGatewayPool 管理 Agent 侧按 Hub 下发的 SyncGateways 清单自动建立的并行边缘网关数据隧道。
// Agent 永远只需配置 1 个 Hub 地址，边缘网关的扩容、摘流、宕机替换均由 Hub 动态驱动；
// 空闲期只保活 minLanes（默认 1 条）减少空跑保活包，高并发时自动按需拉起至 maxLanes（默认 4~16 条）。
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
// 新增或地址变更的网关立即拉起初始通道并启动按需扩缩监测；被移除或排空的网关立即取消并优雅断连。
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

	// 1. 移除已下线或被排空的旧网关；若仅是候选 IP 池增减则热更新端点池避免无谓踢断在途隧道
	for uid, cur := range p.conns {
		next, ok := desired[uid]
		if !ok {
			cur.cancel()
			delete(p.conns, uid)
			fmt.Printf("[%s] 已按 Hub 调度摘除边缘网关数据隧道：gateway=%s\n",
				time.Now().Format("2006-01-02 15:04:05"), uid)
			continue
		}
		candList, sig := gatewayCandidateList(next)
		if sig != cur.wsSig {
			cur.wsURL = strings.TrimSpace(next.AgentWSURL)
			cur.wsSig = sig
			if cur.epPool != nil {
				cur.epPool.ReplaceConfigured(candList)
			}
		}
	}

	// 2. 为新分配的边缘网关拉起最小保活通道（默认 1 条），并按本地并发流负载按需懒扩至 maxLanes
	minLanes, maxLanes := resolveAgentTunnelLaneBounds()
	for uid, gw := range desired {
		if _, exists := p.conns[uid]; exists {
			continue
		}
		wsURL := strings.TrimSpace(gw.AgentWSURL)
		candList, sig := gatewayCandidateList(gw)
		epPool := netpool.NewEndpointPool(strings.Join(candList, ","), netpool.SchemeWS, "/agent/connect")
		cCtx, cancel := context.WithCancel(p.rootCtx)
		conn := &edgeGatewayConn{
			uid:      uid,
			wsURL:    wsURL,
			wsSig:    sig,
			epPool:   epPool,
			minLanes: minLanes,
			maxLanes: maxLanes,
			rootCtx:  cCtx,
			cancel:   cancel,
			lanes:    make(map[int]*laneSlot, maxLanes),
		}
		p.conns[uid] = conn
		for lane := 0; lane < minLanes; lane++ {
			p.startLane(conn, lane)
		}
		if maxLanes > minLanes {
			go p.runLazyLaneScaler(conn)
		}
	}
}

func (p *edgeGatewayPool) startLane(conn *edgeGatewayConn, lane int) {
	conn.mu.Lock()
	if _, exists := conn.lanes[lane]; exists {
		conn.mu.Unlock()
		return
	}
	laneCtx, cancel := context.WithCancel(conn.rootCtx)
	slot := &laneSlot{lane: lane, cancel: cancel}
	conn.lanes[lane] = slot
	conn.mu.Unlock()

	go p.runGatewayLoop(laneCtx, conn, slot)
}

func (p *edgeGatewayPool) stopHighestExtraLane(conn *edgeGatewayConn) {
	conn.mu.Lock()
	defer conn.mu.Unlock()
	if len(conn.lanes) <= conn.minLanes {
		return
	}
	highest := -1
	for lane := range conn.lanes {
		if lane > highest {
			highest = lane
		}
	}
	if highest >= conn.minLanes {
		if slot, ok := conn.lanes[highest]; ok {
			slot.cancel()
			delete(conn.lanes, highest)
		}
	}
}

func (p *edgeGatewayPool) runLazyLaneScaler(conn *edgeGatewayConn) {
	ticker := time.NewTicker(lazyLaneCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-conn.rootCtx.Done():
			return
		case now := <-ticker.C:
			conn.mu.Lock()
			openLanes := len(conn.lanes)
			maxStreams := 0
			totalStreams := 0
			nextLane := 0
			for lane, slot := range conn.lanes {
				if lane >= nextLane {
					nextLane = lane + 1
				}
				if slot.session != nil && !slot.session.IsClosed() {
					n := slot.session.NumStreams()
					totalStreams += n
					if n > maxStreams {
						maxStreams = n
					}
				}
			}
			action := evaluateLazyLaneAction(openLanes, conn.minLanes, conn.maxLanes, maxStreams, totalStreams, &conn.lowLoadAt, now)
			conn.mu.Unlock()

			if action > 0 {
				p.startLane(conn, nextLane)
			} else if action < 0 {
				p.stopHighestExtraLane(conn)
			}
		}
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

func (p *edgeGatewayPool) runGatewayLoop(ctx context.Context, conn *edgeGatewayConn, slot *laneSlot) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		targetURL := conn.wsURL
		var latency time.Duration
		if conn.epPool != nil {
			if picked, rtt := conn.epPool.PickFastest(ctx); picked != "" {
				targetURL = picked
				latency = rtt
			}
		}
		start := time.Now()
		err := p.connectOnce(ctx, conn, slot, targetURL, latency)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > 30*time.Second {
			backoff = time.Second
		}
		fastRetry := false
		nextTarget := targetURL
		total := 1
		if conn.epPool != nil {
			fastRetry, nextTarget, total = conn.epPool.MarkFailure(targetURL)
		}
		waitDur := backoff
		if fastRetry {
			waitDur = 300 * time.Millisecond
		}
		if err != nil && slot.lane == 0 {
			fmt.Fprintf(os.Stderr, "[%s] 边缘网关(%s %s)数据隧道断开：%v（%s）\n",
				time.Now().Format("2006-01-02 15:04:05"), conn.uid, targetURL, err, FormatFailoverWait(fastRetry, nextTarget, total, backoff))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(waitDur):
			if !fastRetry && backoff < 30*time.Second {
				backoff *= 2
				if backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
			}
		}
	}
}

func (p *edgeGatewayPool) connectOnce(ctx context.Context, conn *edgeGatewayConn, slot *laneSlot, targetURL string, latency time.Duration) error {
	header := http.Header{}
	header.Set("X-Agent-ID", p.parent.NodeUID)
	header.Set("X-Agent-Token", p.parent.AgentToken)
	header.Set("X-Tunnel-Purpose", "edge-data")
	header.Set("X-Tunnel-Lane", strconv.Itoa(slot.lane))

	dialer := websocket.Dialer{
		HandshakeTimeout: 15 * time.Second,
	}
	ws, resp, err := dialer.DialContext(ctx, targetURL, header)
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
	if conn.epPool != nil {
		conn.epPool.MarkConnected(targetURL, latency)
	}
	conn.mu.Lock()
	slot.session = session
	conn.mu.Unlock()
	defer func() {
		conn.mu.Lock()
		if slot.session == session {
			slot.session = nil
		}
		conn.mu.Unlock()
		_ = session.Close()
	}()

	if slot.lane == 0 {
		fmt.Printf("[%s] 已建立边缘网关数据隧道池（最小 %d / 最大 %d 通道按需懒扩）：node=%s -> gateway=%s (%s)\n",
			time.Now().Format("2006-01-02 15:04:05"), conn.minLanes, conn.maxLanes, p.parent.NodeUID, conn.uid, targetURL)
	}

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
	hdr, err := readProxyHeader(br)
	if err != nil || p.parent.Handler == nil {
		return
	}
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
