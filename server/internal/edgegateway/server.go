package edgegateway

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/yamux"
	"golang.org/x/sync/singleflight"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/gateway"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	// defaultEdgeMaxConns 纯边缘网关单实例 HTTP 短请求并发硬上限（可通过 FNDECK_MAX_CONNS 调整）。
	defaultEdgeMaxConns = 8192
	// defaultEdgeMaxLongConns 纯边缘网关单实例 WebSocket / SSE / L4 TCP 长连接独立并发上限（可通过 FNDECK_MAX_LONG_CONNS 调整）。
	defaultEdgeMaxLongConns = 50000
)

// Server 为纯边缘零主库入口 HTTP/HTTPS 服务，与 proxy.go、ws_hijack.go、balancer.go、l4_proxy.go 按职责拆分：
// - server.go：入口鉴权、HTTP/长连接双闸门、/health 探针、/agent/connect 防爆破多通道隧道接管、域名路由、静态站点直出；
// - proxy.go / ws_hijack.go：直连 Ingress、WebSocket Hijack 零拷贝直通、共享 Transport 池与跨网关兜底转发；
// - balancer.go / l4_proxy.go：多节点路由与一致性哈希粘性路由、四层裸 TCP 与 UDP(KCP) 端口池转发。
type Server struct {
	gatewayUID      string
	store           *Store
	agentHub        *tunnel.Hub
	hubClient       *HubClient
	reporter        *Reporter
	upgrader        websocket.Upgrader
	activeConns     atomic.Int64
	activeLongConns atomic.Int64
	maxConns        int64
	maxLongConns    int64
	maxPerIP        int
	selector        *BackendSelector
	tunnelTrPool    *tunnelTransportPool
	l4PortRange     string

	// hostedApps 记录本会话期间已确认托管的 "<node_uid>:<app_id>"，节点重连时清空以触发首包自愈。
	hostedMu    sync.RWMutex
	hostedApps  map[string]struct{}
	healGroup   singleflight.Group
	staticGroup singleflight.Group // 合并并发静态文件回源，防止热点文件缓存未命中击穿 Hub
}

// NewServer 组装纯边缘网关请求处理器，并绑定本地 CC 清洗事件到联防上报队列。
func NewServer(gatewayUID string, store *Store, agentHub *tunnel.Hub, hubClient *HubClient, reporter *Reporter) *Server {
	if agentHub == nil {
		agentHub = tunnel.NewHub()
	}
	s := &Server{
		gatewayUID:   strings.TrimSpace(gatewayUID),
		store:        store,
		agentHub:     agentHub,
		hubClient:    hubClient,
		reporter:     reporter,
		maxConns:     defaultEdgeMaxConns,
		maxLongConns: defaultEdgeMaxLongConns,
		selector:     NewBackendSelector(),
		tunnelTrPool: newTunnelTransportPool(),
		hostedApps:   make(map[string]struct{}),
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return true },
		},
	}
	// 将本地 CC/扫描清洗事件接入去重上报队列，由 Hub 1~2 秒内广播全网所有边缘网关与全部 Agent。
	if reporter != nil {
		secguard.SetSyncHooks(s.gatewayUID, func(entry secguard.BanSyncEntry) {
			reporter.EnqueueBan(entry)
		}, nil)
	}
	return s
}

// SetConnLimits 配置 HTTP 并发上限与单 IP 并发上限（<=0 保持安全基线默认值）。
func (s *Server) SetConnLimits(maxTotal int64, maxPerIP int) {
	if maxTotal > 0 {
		s.maxConns = maxTotal
	}
	if maxPerIP > 0 {
		s.maxPerIP = maxPerIP
	}
}

// SetLongConnLimit 配置 WebSocket / SSE / L4 TCP 长连接独立全局并发上限。
func (s *Server) SetLongConnLimit(maxLong int64) {
	if maxLong > 0 {
		s.maxLongConns = maxLong
	}
}

// SetL4PortRange 记录当前网关启用的四层端口池文本，供 /health 观测输出。
func (s *Server) SetL4PortRange(r string) {
	s.l4PortRange = strings.TrimSpace(r)
}

// Selector 返回当前边缘网关复用的多后端路由选择器（供四层代理复用）。
func (s *Server) Selector() *BackendSelector {
	return s.selector
}

// AddLongConns 增减活跃长连接计数（供四层 TCP 与 WS 长连接共用观测口径）。
func (s *Server) AddLongConns(delta int64) {
	s.activeLongConns.Add(delta)
}

// ActiveConns 返回当前边缘网关正在处理的 HTTP 并发请求数。
func (s *Server) ActiveConns() int {
	return int(s.activeConns.Load())
}

// ActiveLongConns 返回当前边缘网关承载的活跃 WebSocket / L4 长连接总数。
func (s *Server) ActiveLongConns() int {
	return int(s.activeLongConns.Load())
}

// ServeHTTP 实现标准 http.Handler，统一承接 HTTP(:8000)、SNI HTTPS(:8443) 与单元测试。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/health":
		s.handleHealth(w)
		return
	case "/agent/connect":
		s.handleAgentConnect(w, r)
		return
	}

	isWS := gateway.IsWebSocketUpgradeRequest(r)
	if isWS {
		// 长连接使用独立全局并发闸门（默认 5 万），避免与 HTTP 短请求互相挤占或受低阈值限制
		curLong := s.activeLongConns.Add(1)
		defer s.activeLongConns.Add(-1)
		if s.maxLongConns > 0 && curLong > s.maxLongConns {
			w.Header().Set("Retry-After", "2")
			writeEdgeJSON(w, http.StatusServiceUnavailable, "边缘网关当前长连接数已达保护上限，请稍后重试")
			return
		}
	} else {
		// HTTP 短请求全局过载保护
		cur := s.activeConns.Add(1)
		defer s.activeConns.Add(-1)
		if s.maxConns > 0 && cur > s.maxConns {
			w.Header().Set("Retry-After", "2")
			writeEdgeJSON(w, http.StatusServiceUnavailable, "边缘网关当前并发已达保护上限，请稍后重试")
			return
		}
	}

	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
	w.Header().Set("X-Fndeck-Gateway", s.gatewayUID)

	// 1. 最外层安全防护：白名单、全网联防封禁 IP、畸形 Host、规范化漏洞扫描拦截、单 IP 秒级限流与 CC 自动清洗。
	clientIP, dec := secguard.CheckRequest(r.Context(), r)
	if dec != nil {
		writeEdgeJSON(w, dec.HTTPStatus, dec.Message)
		return
	}
	// 1.5 单 IP 并发连接闸门：长连接场景放宽至 8 倍（兼容公司/校园网 NAT 出口同 IP 多玩家长连接），同时挡住慢连接攻击。
	ipLimit := s.maxPerIP
	if isWS && ipLimit > 0 {
		ipLimit = ipLimit * 8
	}
	releaseIPConn, connDec := secguard.AcquireIPConnSlot(r.Context(), clientIP, ipLimit)
	if connDec != nil {
		w.Header().Set("Retry-After", "2")
		writeEdgeJSON(w, connDec.HTTPStatus, connDec.Message)
		return
	}
	defer releaseIPConn()

	// 1.8 剥离外部客户端伪造的内部请求头，防止欺骗后端应用绕过自定义域名或来源 IP 校验。
	gateway.StripExternalInternalHeaders(r)

	// 2. 纯内存匹配泛域名或自定义独立域名（0 次访问数据库、0 次穿透 Hub）。
	route, customHost, ok := s.resolveRoute(r)
	if !ok {
		secguard.RecordAnomaly(r.Context(), clientIP, "subdomain_404", 2)
		writeEdgeJSON(w, http.StatusNotFound, "目标应用不存在")
		return
	}
	if customHost != "" {
		r.Header.Set("X-Fndeck-Custom-Domain", customHost)
	}
	s.serveApp(w, r, route, clientIP)
}

func (s *Server) handleHealth(w http.ResponseWriter) {
	pendingLogs, droppedLogs := 0, int64(0)
	if s.reporter != nil {
		pendingLogs, droppedLogs = s.reporter.Stats()
	}
	statusCode := http.StatusOK
	statusText := "ok"
	if s.store.IsDraining() {
		statusCode = http.StatusServiceUnavailable
		statusText = "draining"
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":            statusText,
		"role":              consts.HubRoleGateway,
		"gateway_uid":       s.gatewayUID,
		"region":            s.store.GatewayRegion(),
		"version":           consts.CurrentVersion(),
		"snapshot_version":  s.store.SnapshotVersion(),
		"connected_agents":  len(s.agentHub.OnlineLocalNodeUIDs()),
		"active_conns":      s.ActiveConns(),
		"active_long_conns": s.ActiveLongConns(),
		"l4_port_range":     s.l4PortRange,
		"blocked_ips":       secguard.LocalBanCount(),
		"pending_logs":      pendingLogs,
		"dropped_logs":      droppedLogs,
		"control_traffic":   tunnel.SnapshotControlTrafficStats(),
	})
}

func (s *Server) handleAgentConnect(w http.ResponseWriter, r *http.Request) {
	// 防爆破前置门禁：已被黑名单或全网联防封禁的攻击者 IP 直接 403 秒拒
	if _, dec := secguard.CheckTunnelAuthPrecheck(r.Context(), r); dec != nil {
		writeEdgeJSON(w, dec.HTTPStatus, dec.Message)
		return
	}
	nodeUID := strings.TrimSpace(r.Header.Get("X-Agent-ID"))
	agentToken := strings.TrimSpace(r.Header.Get("X-Agent-Token"))
	if nodeUID == "" || agentToken == "" {
		secguard.RecordAuthFailure(r.Context(), r, "edge_agent_missing_auth")
		writeEdgeJSON(w, http.StatusUnauthorized, "缺少 X-Agent-ID 或 X-Agent-Token 节点认证头")
		return
	}
	if !s.store.VerifyAgentToken(nodeUID, agentToken) {
		secguard.RecordAuthFailure(r.Context(), r, "edge_agent_bad_token")
		writeEdgeJSON(w, http.StatusUnauthorized, "节点认证令牌无效或节点尚未同步至边缘网关")
		return
	}
	ws, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	session, err := yamux.Client(tunnel.WrapWebSocketConn(ws), tunnel.NewYamuxConfig())
	if err != nil {
		_ = ws.Close()
		return
	}
	// 算力节点刚重连或断线时清理其本地已托管缓存，确保休眠应用在首包请求时经 Hub 完成自愈重下发。
	s.clearNodeHosted(nodeUID)
	s.agentHub.AttachExternalSession(nodeUID, secguard.ExtractRealClientIP(r), session)
	s.clearNodeHosted(nodeUID)
}

func (s *Server) resolveRoute(r *http.Request) (*tunnel.EdgeAppRoute, string, bool) {
	if prefix, matched := gateway.ExtractSubdomainPrefix(r.Host, s.store.BaseDomain()); matched {
		for _, cand := range gateway.SplitSubdomainCandidates(prefix) {
			if rec, ok := s.store.LookupBySlug(cand.WsSlug, cand.AppSlug); ok {
				return rec, "", true
			}
		}
	}
	host := strings.ToLower(strings.TrimSpace(r.Host))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host != "" {
		if rec, ok := s.store.LookupByCustomDomain(host); ok {
			return rec, host, true
		}
	}
	return nil, "", false
}

func (s *Server) serveApp(w http.ResponseWriter, r *http.Request, route *tunnel.EdgeAppRoute, clientIP string) {
	if route.MigratingFrozen {
		w.Header().Set("Retry-After", "5")
		writeEdgeJSON(w, http.StatusServiceUnavailable, "应用正在进行跨节点数据迁移，请数秒后重试")
		return
	}

	// 0. 按应用路由策略（最少连接 / 轮询 / 按 room_id 等一致性哈希粘性路由 + 显式实例定向 + 同区亲和）选出目标算力节点与实例参数
	isReachable := func(uid string) bool {
		if info, ok := s.store.LookupNode(uid); ok && strings.TrimSpace(info.DirectIngressURL) != "" {
			return true
		}
		return s.agentHub.HasLocalSession(uid) || s.store.LookupPeerGateway(uid) != ""
	}
	target := s.selector.SelectRouteTarget(route, r, clientIP, s.store.GatewayRegion(), isReachable)
	targetNodeUID := target.NodeUID
	if targetNodeUID == "" {
		targetNodeUID = route.AssignedNodeUID
		target.NodeUID = targetNodeUID
	}

	// 校验是否来自受信任相邻边缘网关的内部一跳兜底转发（须通过派生 HMAC 签名校验）：
	// 验签通过时免重复扣减 QPS 限流、免重复计费与重复日志，且严禁再次二次跳转；
	// 外部伪造的 X-Fndeck-Peer-Hop 头因验签不通过将被视作普通外网请求，杜绝越权绕过。
	peerVerified := strings.TrimSpace(r.Header.Get(tunnel.HeaderPeerHop)) != "" &&
		tunnel.VerifyPeerRequestWithSecret(s.store.PeerSecret(), r, targetNodeUID)

	// 1. 应用级本地令牌桶 QPS 限流（零中心 Redis 依赖，跨网关受信任内部转发不重复限流）
	if !peerVerified && !s.store.AllowAppQPS(route.AppID, route.RateLimitQPS) {
		secguard.RecordAnomaly(r.Context(), clientIP, "app_qps_limit", 1)
		writeEdgeJSON(w, http.StatusTooManyRequests, "请求频率超过该应用限流阈值")
		return
	}

	// 2. 应用级访问令牌校验（复用中心网关统一提取口径）
	if route.AuthMode == consts.AppAuthToken {
		provided := gateway.ExtractAppAccessToken(r)
		if provided == "" || crypto.SHA256Hex(provided) != strings.TrimSpace(route.AccessTokenHash) {
			writeEdgeJSON(w, http.StatusUnauthorized, "该应用已开启访问保护，请提供有效访问令牌")
			return
		}
	}

	// 3. 静态站点优先直出（复用了中心网关防串站缓存头策略，命中本地 LRU 0 回源）
	isWS := gateway.IsWebSocketUpgradeRequest(r)
	hasBackend := route.ActiveReleaseID > 0
	if !peerVerified && (r.Method == http.MethodGet || r.Method == http.MethodHead) && !isWS {
		if ent, hit := MatchStaticEntry(route.StaticSite, hasBackend, r.URL.Path); hit {
			if route.StaticBlock != nil {
				writeEdgeJSON(w, route.StaticBlock.HTTPStatus, route.StaticBlock.Message)
				return
			}
			s.serveStaticHit(w, r, route, ent)
			return
		}
	}

	if !hasBackend {
		writeEdgeJSON(w, http.StatusNotFound, "应用尚未发布后端版本，且目标静态页面不存在")
		return
	}
	if !peerVerified && route.FnBlock != nil {
		writeEdgeJSON(w, route.FnBlock.HTTPStatus, route.FnBlock.Message)
		return
	}

	nodeInfo, hasNode := s.store.LookupNode(targetNodeUID)
	if !hasNode || targetNodeUID == "" {
		writeEdgeJSON(w, http.StatusServiceUnavailable, "应用尚未分配可用执行节点")
		return
	}

	// 4. 冷启动并发闸门：当目标应用处于休眠态时限制单池/单 IP 并发唤醒速率，防止批量冷启动打爆算力宿主机。
	wasColdStart := !peerVerified && route.Status == consts.AppStatusSleeping
	if wasColdStart {
		releaseSlot, csDec := secguard.AcquireColdStartSlot(r.Context(), route.PoolID, route.AppID, clientIP)
		if csDec != nil {
			w.Header().Set("Retry-After", "3")
			writeEdgeJSON(w, csDec.HTTPStatus, csDec.Message)
			return
		}
		defer releaseSlot()
	}

	started := time.Now()
	var (
		firstRespAt   time.Time
		firstRespOnce sync.Once
	)
	markFirstResp := func() {
		firstRespOnce.Do(func() {
			firstRespAt = time.Now()
		})
	}
	cw := &gateway.CountingResponseWriter{ResponseWriter: w}
	proxyStatus, wsEgress := s.dispatchUpstream(w, cw, r, route, target, nodeInfo, clientIP, peerVerified, isWS, markFirstResp)
	if proxyStatus == 0 {
		return
	}
	egressTotal := cw.BytesWritten
	if wsEgress > egressTotal {
		egressTotal = wsEgress
	}
	// 仅在入口边缘网关（非跨网关受信任兜底一跳）记录日志与计费，彻底消除跨网关转发导致的双倍计费。
	// 若为冷启动请求，从上游首包到达时间起算算力活跃时长，剔除容器冷启动等待时间（与中心网关口径一致）。
	if !peerVerified && s.reporter != nil {
		now := time.Now()
		totalElapsed := now.Sub(started)
		activeSec := totalElapsed.Seconds()
		if wasColdStart {
			if !firstRespAt.IsZero() {
				activeSec = now.Sub(firstRespAt).Seconds()
			} else {
				activeSec = 0
			}
		}
		s.reporter.RecordRequest(route, telemetry.CategoryFn, r.Method, r.URL.Path, proxyStatus,
			float64(totalElapsed.Microseconds())/1000.0, egressTotal, activeSec)
	}
}

func (s *Server) serveStaticHit(w http.ResponseWriter, r *http.Request, route *tunnel.EdgeAppRoute, ent *tunnel.EdgeStaticEntry) {
	started := time.Now()
	data, err := s.loadStaticBlob(r.Context(), route.AppID, ent.StorageKey)
	if err != nil {
		writeEdgeJSON(w, http.StatusBadGateway, "读取静态站点文件失败")
		return
	}
	w.Header().Set("Content-Type", ent.ContentType)
	gateway.ApplyStaticSiteCacheHeaders(w.Header(), ent.ContentType)
	w.WriteHeader(http.StatusOK)
	var written int64
	if r.Method == http.MethodGet {
		_, _ = w.Write(data)
		written = int64(len(data))
	}
	if s.reporter != nil {
		s.reporter.RecordRequest(route, telemetry.CategoryStatic, r.Method, r.URL.Path, http.StatusOK,
			float64(time.Since(started).Microseconds())/1000.0, written, 0)
	}
}

func writeEdgeJSON(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"code":    status,
		"message": msg,
	})
}
