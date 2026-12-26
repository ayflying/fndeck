package edgegateway

import (
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	udpSessionIdleTimeout = 60 * time.Second
	maxUDPSessionsPerPort = 65536
)

// ParseL4PortRange 解析环境变量 FNDECK_L4_PORT_RANGE（如 "30000-39999"）。
func ParseL4PortRange(raw string) (minPort, maxPort int) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, 0
	}
	parts := strings.Split(s, "-")
	if len(parts) != 2 {
		return 0, 0
	}
	lo, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	hi, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || lo < 1024 || hi > 65535 || lo > hi {
		return 0, 0
	}
	return lo, hi
}

type l4PortBinding struct {
	key           string // "tcp:30001" 或 "udp:30001"
	appID         int64
	protocol      string
	containerPort int
	publicPort    int
	cancel        context.CancelFunc
	tcpListener   net.Listener
	udpConn       net.PacketConn
}

type udpClientSession struct {
	sessionID  uint32
	clientAddr net.Addr
	nodeUID    string
	directConn *net.UDPConn // 直连/组网节点零封装 UDP 透传句柄（优先于 QUIC 隧道）
	viaQuic    bool
	lastActive int64
}

// L4ProxyManager 管理边缘网关动态四层裸 TCP 与 UDP(KCP) 端口池监听：
// - 根据 Hub 下发的 EdgeSnapshot.Apps[*].L4Ports 差量启停公网监听端口；
// - 裸 TCP：走零 HTTP 栈开销双向拷贝（直连优先，NAT 走并行 yamux 隧道池）；
// - UDP/KCP：直连/组网节点直接原生 UDP→UDP 透传；NAT 节点经 QUIC Unreliable Datagram 透传，杜绝 TCP-over-TCP 队头阻塞。
type L4ProxyManager struct {
	minPort    int
	maxPort    int
	store      *Store
	agentHub   *tunnel.Hub
	quicUDP    *tunnel.QuicUDPServer
	selector   *BackendSelector
	onLong     func(delta int64)
	maxLong    int64
	maxPerIP   int
	activeLong atomic.Int64

	mu       sync.Mutex
	rootCtx  context.Context
	bindings map[string]*l4PortBinding

	udpMu       sync.RWMutex
	udpBySessID map[uint32]*udpReplyTarget
	nextSessID  atomic.Uint32
}

type udpReplyTarget struct {
	frontConn  net.PacketConn
	clientAddr net.Addr
}

// NewL4ProxyManager 创建边缘网关四层 TCP/UDP(KCP) 转发管理器。
func NewL4ProxyManager(
	ctx context.Context,
	portRange string,
	store *Store,
	agentHub *tunnel.Hub,
	quicUDP *tunnel.QuicUDPServer,
	selector *BackendSelector,
	onLong func(delta int64),
) *L4ProxyManager {
	lo, hi := ParseL4PortRange(portRange)
	mgr := &L4ProxyManager{
		minPort:     lo,
		maxPort:     hi,
		store:       store,
		agentHub:    agentHub,
		quicUDP:     quicUDP,
		selector:    selector,
		onLong:      onLong,
		rootCtx:     ctx,
		bindings:    make(map[string]*l4PortBinding),
		udpBySessID: make(map[uint32]*udpReplyTarget),
	}
	if quicUDP != nil {
		quicUDP.SetReplySink(mgr.handleQuicUDPReply)
	}
	return mgr
}

// SetConnLimits 配置四层 TCP 代理的全局长连接与单 IP 并发保护上限，防止端口洪峰打爆文件描述符。
func (m *L4ProxyManager) SetConnLimits(maxLong int64, maxPerIP int) {
	if m == nil {
		return
	}
	if maxLong > 0 {
		m.maxLong = maxLong
	}
	if maxPerIP > 0 {
		m.maxPerIP = maxPerIP
	}
}

// Enabled 返回是否已启用四层端口池。
func (m *L4ProxyManager) Enabled() bool {
	return m != nil && m.minPort > 0 && m.maxPort >= m.minPort
}

// RangeString 返回当前四层端口池文本（如 "30000-39999"）。
func (m *L4ProxyManager) RangeString() string {
	if !m.Enabled() {
		return ""
	}
	return fmt.Sprintf("%d-%d", m.minPort, m.maxPort)
}

// SyncFromSnapshot 根据最新内存路由快照差量启停四层 TCP / UDP 监听端口。
func (m *L4ProxyManager) SyncFromSnapshot(snap *tunnel.EdgeSnapshot) {
	if !m.Enabled() || snap == nil {
		return
	}
	type wantItem struct {
		appID         int64
		protocol      string
		containerPort int
		publicPort    int
	}
	desired := make(map[string]wantItem)
	for _, app := range snap.Apps {
		if app.ActiveReleaseID <= 0 || app.FnBlock != nil {
			continue
		}
		for _, p := range app.L4Ports {
			if !p.Enabled || p.PublicPort < m.minPort || p.PublicPort > m.maxPort {
				continue
			}
			proto := strings.ToLower(strings.TrimSpace(p.Protocol))
			if proto != consts.ProtocolTCP && proto != consts.ProtocolUDP {
				continue
			}
			key := fmt.Sprintf("%s:%d", proto, p.PublicPort)
			desired[key] = wantItem{
				appID:         app.AppID,
				protocol:      proto,
				containerPort: p.ContainerPort,
				publicPort:    p.PublicPort,
			}
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	for key, cur := range m.bindings {
		want, ok := desired[key]
		if !ok || want.appID != cur.appID || want.containerPort != cur.containerPort {
			m.closeBindingLocked(cur)
			delete(m.bindings, key)
		}
	}

	for key, want := range desired {
		if _, exists := m.bindings[key]; exists {
			continue
		}
		if b, err := m.startBindingLocked(key, want.appID, want.protocol, want.containerPort, want.publicPort); err == nil && b != nil {
			m.bindings[key] = b
		}
	}
}

// CloseAll 优雅关闭全部四层监听端口。
func (m *L4ProxyManager) CloseAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, b := range m.bindings {
		m.closeBindingLocked(b)
		delete(m.bindings, k)
	}
}

func (m *L4ProxyManager) closeBindingLocked(b *l4PortBinding) {
	if b.cancel != nil {
		b.cancel()
	}
	if b.tcpListener != nil {
		_ = b.tcpListener.Close()
	}
	if b.udpConn != nil {
		_ = b.udpConn.Close()
	}
}

func (m *L4ProxyManager) startBindingLocked(key string, appID int64, proto string, cPort, pubPort int) (*l4PortBinding, error) {
	bCtx, cancel := context.WithCancel(m.rootCtx)
	addr := fmt.Sprintf(":%d", pubPort)
	if proto == consts.ProtocolTCP {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			cancel()
			return nil, err
		}
		b := &l4PortBinding{
			key:           key,
			appID:         appID,
			protocol:      proto,
			containerPort: cPort,
			publicPort:    pubPort,
			cancel:        cancel,
			tcpListener:   ln,
		}
		go m.serveTCPListener(bCtx, b)
		return b, nil
	}
	pc, err := net.ListenPacket("udp", addr)
	if err != nil {
		cancel()
		return nil, err
	}
	b := &l4PortBinding{
		key:           key,
		appID:         appID,
		protocol:      proto,
		containerPort: cPort,
		publicPort:    pubPort,
		cancel:        cancel,
		udpConn:       pc,
	}
	go m.serveUDPListener(bCtx, b)
	return b, nil
}

func (m *L4ProxyManager) serveTCPListener(ctx context.Context, b *l4PortBinding) {
	for {
		conn, err := b.tcpListener.Accept()
		if err != nil {
			return
		}
		go m.handleTCPConn(ctx, b, conn)
	}
}

func (m *L4ProxyManager) handleTCPConn(ctx context.Context, b *l4PortBinding, clientConn net.Conn) {
	defer clientConn.Close()
	clientIP := extractRemoteIP(clientConn.RemoteAddr())
	if _, banned := secguard.IsIPBannedLocal(clientIP); banned {
		return
	}
	curLong := m.activeLong.Add(1)
	defer m.activeLong.Add(-1)
	if m.maxLong > 0 && curLong > m.maxLong {
		return
	}
	if m.maxPerIP > 0 {
		releaseIP, dec := secguard.AcquireIPConnSlot(ctx, clientIP, m.maxPerIP)
		if dec != nil {
			return
		}
		defer releaseIP()
	}
	if m.onLong != nil {
		m.onLong(1)
		defer m.onLong(-1)
	}
	route, ok := m.store.LookupByAppID(b.appID)
	if !ok || route.ActiveReleaseID <= 0 || route.FnBlock != nil || route.MigratingFrozen {
		return
	}
	nodeUID, backend := m.selector.SelectBackend(route, nil, clientIP, m.isNodeReachable)
	if nodeUID == "" {
		return
	}

	var (
		upstream net.Conn
		err      error
	)
	// 优先走同内网/组网直连 TCP（跳过隧道），否则走多通道 yamux 数据隧道池
	if directAddr := resolveDirectL4Addr(backend, consts.ProtocolTCP, b.containerPort); directAddr != "" {
		upstream, err = net.DialTimeout("tcp", directAddr, 3*time.Second)
	}
	if upstream == nil {
		hdr := tunnel.ProxyHeader{
			AppID:         route.AppID,
			WorkspaceSlug: route.WorkspaceSlug,
			AppSlug:       route.AppSlug,
			ClientIP:      clientIP,
			Protocol:      consts.ProtocolTCP,
			ContainerPort: b.containerPort,
		}
		upstream, err = m.agentHub.DialProxy(ctx, nodeUID, hdr)
	}
	if err != nil || upstream == nil {
		return
	}
	defer upstream.Close()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		buf := edgeBufferPool.Get()
		defer edgeBufferPool.Put(buf)
		_, _ = io.CopyBuffer(upstream, clientConn, buf)
		if tc, ok := upstream.(interface{ CloseWrite() error }); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		buf := edgeBufferPool.Get()
		defer edgeBufferPool.Put(buf)
		_, _ = io.CopyBuffer(clientConn, upstream, buf)
		if tc, ok := clientConn.(interface{ CloseWrite() error }); ok {
			_ = tc.CloseWrite()
		}
	}()
	wg.Wait()
}

func (m *L4ProxyManager) serveUDPListener(ctx context.Context, b *l4PortBinding) {
	var (
		mu       sync.Mutex
		sessions = make(map[string]*udpClientSession)
	)
	defer func() {
		mu.Lock()
		for k, s := range sessions {
			m.cleanupUDPSession(s)
			delete(sessions, k)
		}
		mu.Unlock()
	}()

	// 定时回收空闲 UDP 客户端会话，防止无连接 UDP 泛洪撑爆内存
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cutoff := time.Now().Add(-udpSessionIdleTimeout).UnixNano()
				mu.Lock()
				for k, s := range sessions {
					if s.lastActive < cutoff {
						m.cleanupUDPSession(s)
						delete(sessions, k)
					}
				}
				mu.Unlock()
			}
		}
	}()

	buf := make([]byte, 2048)
	for {
		n, remoteAddr, err := b.udpConn.ReadFrom(buf)
		if err != nil {
			return
		}
		clientIP := extractRemoteIP(remoteAddr)
		if _, banned := secguard.IsIPBannedLocal(clientIP); banned {
			continue
		}
		addrKey := remoteAddr.String()

		mu.Lock()
		sess := sessions[addrKey]
		if sess != nil {
			sess.lastActive = time.Now().UnixNano()
		}
		mu.Unlock()

		if sess == nil {
			route, ok := m.store.LookupByAppID(b.appID)
			if !ok || route.ActiveReleaseID <= 0 || route.FnBlock != nil || route.MigratingFrozen {
				continue
			}
			nodeUID, backend := m.selector.SelectBackend(route, nil, clientIP, func(uid string) bool {
				return m.isUDPBackendReachable(route, uid, b.containerPort)
			})
			if nodeUID == "" {
				continue
			}
			sessID := m.nextSessID.Add(1)
			newSess := &udpClientSession{
				sessionID:  sessID,
				clientAddr: remoteAddr,
				nodeUID:    nodeUID,
				lastActive: time.Now().UnixNano(),
			}
			// 优先级 1：直连/组网节点直接原生 UDP → UDP 透传（零封装、零队头阻塞）
			if directAddr := resolveDirectL4Addr(backend, consts.ProtocolUDP, b.containerPort); directAddr != "" {
				if raddr, rErr := net.ResolveUDPAddr("udp", directAddr); rErr == nil {
					if dc, dErr := net.DialUDP("udp", nil, raddr); dErr == nil {
						newSess.directConn = dc
						go pumpDirectUDPReply(ctx, b.udpConn, remoteAddr, dc)
					}
				}
			}
			// 优先级 2：NAT 节点经 QUIC Unreliable Datagram 透传（原生 UDP 无队头阻塞）
			if newSess.directConn == nil && m.quicUDP != nil && m.quicUDP.HasNode(nodeUID) {
				newSess.viaQuic = true
				m.udpMu.Lock()
				m.udpBySessID[sessID] = &udpReplyTarget{frontConn: b.udpConn, clientAddr: remoteAddr}
				m.udpMu.Unlock()
			}
			if newSess.directConn == nil && !newSess.viaQuic {
				continue
			}

			mu.Lock()
			if len(sessions) < maxUDPSessionsPerPort {
				sessions[addrKey] = newSess
				sess = newSess
			} else {
				m.cleanupUDPSession(newSess)
			}
			mu.Unlock()
		}
		if sess == nil {
			continue
		}
		payload := append([]byte(nil), buf[:n]...)
		if sess.directConn != nil {
			_, _ = sess.directConn.Write(payload)
		} else if sess.viaQuic && m.quicUDP != nil {
			_ = m.quicUDP.SendToNode(sess.nodeUID, b.appID, uint16(b.containerPort), sess.sessionID, payload)
		}
	}
}

func (m *L4ProxyManager) cleanupUDPSession(s *udpClientSession) {
	if s.directConn != nil {
		_ = s.directConn.Close()
	}
	if s.viaQuic {
		m.udpMu.Lock()
		delete(m.udpBySessID, s.sessionID)
		m.udpMu.Unlock()
	}
}

func (m *L4ProxyManager) handleQuicUDPReply(_ string, _ int64, _ uint16, sessionID uint32, payload []byte) {
	m.udpMu.RLock()
	target := m.udpBySessID[sessionID]
	m.udpMu.RUnlock()
	if target != nil && target.frontConn != nil && target.clientAddr != nil {
		_, _ = target.frontConn.WriteTo(payload, target.clientAddr)
	}
}

func (m *L4ProxyManager) isNodeReachable(nodeUID string) bool {
	if m.agentHub != nil && m.agentHub.HasLocalSession(nodeUID) {
		return true
	}
	if m.store != nil && m.store.LookupPeerGateway(nodeUID) != "" {
		return true
	}
	return false
}

func (m *L4ProxyManager) isUDPBackendReachable(route *tunnel.EdgeAppRoute, nodeUID string, containerPort int) bool {
	if m.quicUDP != nil && m.quicUDP.HasNode(nodeUID) {
		return true
	}
	if route != nil {
		for i := range route.Backends {
			if route.Backends[i].NodeUID == nodeUID && resolveDirectL4Addr(&route.Backends[i], consts.ProtocolUDP, containerPort) != "" {
				return true
			}
		}
	}
	return false
}

func pumpDirectUDPReply(ctx context.Context, frontConn net.PacketConn, clientAddr net.Addr, backendConn *net.UDPConn) {
	defer backendConn.Close()
	buf := make([]byte, 2048)
	for {
		_ = backendConn.SetReadDeadline(time.Now().Add(udpSessionIdleTimeout))
		n, err := backendConn.Read(buf)
		if err != nil {
			return
		}
		if ctx.Err() != nil {
			return
		}
		_, _ = frontConn.WriteTo(buf[:n], clientAddr)
	}
}

func resolveDirectL4Addr(backend *tunnel.EdgeAppBackend, proto string, containerPort int) string {
	if backend == nil || strings.TrimSpace(backend.DirectL4Host) == "" || len(backend.L4Ports) == 0 {
		return ""
	}
	hostPort := backend.L4Ports[fmt.Sprintf("%s:%d", proto, containerPort)]
	if hostPort <= 0 {
		return ""
	}
	return net.JoinHostPort(strings.TrimSpace(backend.DirectL4Host), strconv.Itoa(hostPort))
}

func extractRemoteIP(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	return host
}
