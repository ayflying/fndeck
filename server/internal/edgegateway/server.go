package edgegateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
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

// Server 为纯边缘零主库入口 HTTP/HTTPS 服务，负责：
// 1. 暴露 /health（排空维护时返回 503，方便外层 LB/CDN 自动摘流）；
// 2. 暴露 /agent/connect 接收由 Hub 自动调度连入的 Agent 数据隧道；
// 3. 承接全部泛域名与自定义域名公网流量、CC 清洗、静态托管 LRU 直出与隧道/直连转发。
type Server struct {
	gatewayUID  string
	store       *Store
	agentHub    *tunnel.Hub
	hubClient   *HubClient
	reporter    *Reporter
	upgrader    websocket.Upgrader
	activeConns atomic.Int64

	hostedMu   sync.RWMutex
	hostedApps map[string]struct{} // "<node_uid>:<app_id>"，节点重连时自动清空触发首包自愈
	healGroup  singleflight.Group
}

// NewServer 组装纯边缘网关请求处理器，并绑定本地 CC 清洗事件到联防上报队列。
func NewServer(gatewayUID string, store *Store, agentHub *tunnel.Hub, hubClient *HubClient, reporter *Reporter) *Server {
	if agentHub == nil {
		agentHub = tunnel.NewHub()
	}
	s := &Server{
		gatewayUID: strings.TrimSpace(gatewayUID),
		store:      store,
		agentHub:   agentHub,
		hubClient:  hubClient,
		reporter:   reporter,
		hostedApps: make(map[string]struct{}),
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return true },
		},
	}
	// 将本地 CC/扫描清洗事件接入去重上报队列，由 Hub 1~2 秒内广播全网所有网关与 Agent
	if reporter != nil {
		secguard.SetSyncHooks(s.gatewayUID, func(entry secguard.BanSyncEntry) {
			reporter.EnqueueBan(entry)
		}, nil)
	}
	return s
}

// ActiveConns 返回当前边缘网关正在处理的并发请求数。
func (s *Server) ActiveConns() int {
	return int(s.activeConns.Load())
}

// ServeHTTP 实现标准 http.Handler，便于同时挂载 HTTP(:8000)、SNI HTTPS(:8443) 及单元测试 httptest.Server。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/health":
		s.handleHealth(w)
		return
	case "/agent/connect":
		s.handleAgentConnect(w, r)
		return
	}

	s.activeConns.Add(1)
	defer s.activeConns.Add(-1)

	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
	w.Header().Set("X-Fndeck-Gateway", s.gatewayUID)

	// 1. 最外层安全防护：白名单、全网联防封禁 IP、漏洞扫描探测拦截、单 IP 秒级 QPS 限流与 CC 自动清洗
	clientIP, dec := secguard.CheckRequest(r.Context(), r)
	if dec != nil {
		writeEdgeJSON(w, dec.HTTPStatus, dec.Message)
		return
	}

	// 2. 纯内存匹配泛域名或自定义独立域名（0 次访问数据库、0 次请求 Hub）
	route, customHost, ok := s.resolveRoute(r)
	if !ok {
		secguard.RecordAnomaly(r.Context(), clientIP, "subdomain_404", 1)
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
		"status":           statusText,
		"role":             consts.HubRoleGateway,
		"gateway_uid":      s.gatewayUID,
		"version":          consts.CurrentVersion(),
		"snapshot_version": s.store.SnapshotVersion(),
		"connected_agents": len(s.agentHub.OnlineLocalNodeUIDs()),
		"active_conns":     s.ActiveConns(),
		"blocked_ips":      secguard.LocalBanCount(),
		"pending_logs":     pendingLogs,
		"dropped_logs":     droppedLogs,
	})
}

func (s *Server) handleAgentConnect(w http.ResponseWriter, r *http.Request) {
	nodeUID := strings.TrimSpace(r.Header.Get("X-Agent-ID"))
	agentToken := strings.TrimSpace(r.Header.Get("X-Agent-Token"))
	if nodeUID == "" || agentToken == "" {
		writeEdgeJSON(w, http.StatusUnauthorized, "缺少 X-Agent-ID 或 X-Agent-Token 节点认证头")
		return
	}
	if !s.store.VerifyAgentToken(nodeUID, agentToken) {
		writeEdgeJSON(w, http.StatusUnauthorized, "节点认证令牌无效或节点尚未同步至边缘网关")
		return
	}
	ws, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	cfg := yamux.DefaultConfig()
	cfg.KeepAliveInterval = 15 * time.Second
	cfg.ConnectionWriteTimeout = 15 * time.Second
	session, err := yamux.Client(tunnel.WrapWebSocketConn(ws), cfg)
	if err != nil {
		_ = ws.Close()
		return
	}
	// 算力节点刚重连边缘网关时清理其已托管缓存，确保休眠应用在首包请求时经 Hub 完成自愈重下发
	s.clearNodeHosted(nodeUID)
	s.agentHub.AttachExternalSession(nodeUID, secguard.ExtractRealClientIP(r), session)
	s.clearNodeHosted(nodeUID)
}

func (s *Server) clearNodeHosted(nodeUID string) {
	prefix := strings.TrimSpace(nodeUID) + ":"
	s.hostedMu.Lock()
	for k := range s.hostedApps {
		if strings.HasPrefix(k, prefix) {
			delete(s.hostedApps, k)
		}
	}
	s.hostedMu.Unlock()
}

func (s *Server) ensureDockerHosted(ctx context.Context, appID int64, nodeUID string) error {
	if s.hubClient == nil || appID <= 0 || strings.TrimSpace(nodeUID) == "" {
		return nil
	}
	key := fmt.Sprintf("%s:%d", strings.TrimSpace(nodeUID), appID)
	s.hostedMu.RLock()
	_, ok := s.hostedApps[key]
	s.hostedMu.RUnlock()
	if ok {
		return nil
	}
	_, err, _ := s.healGroup.Do(key, func() (any, error) {
		callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		if err := s.hubClient.EnsureHosted(callCtx, appID, nodeUID); err != nil {
			return nil, err
		}
		s.hostedMu.Lock()
		s.hostedApps[key] = struct{}{}
		s.hostedMu.Unlock()
		return nil, nil
	})
	return err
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

	// 1. 应用级本地令牌桶 QPS 限流
	if !s.store.AllowAppQPS(route.AppID, route.RateLimitQPS) {
		secguard.RecordAnomaly(r.Context(), clientIP, "app_qps_limit", 1)
		writeEdgeJSON(w, http.StatusTooManyRequests, "请求频率超过该应用限流阈值")
		return
	}

	// 2. 应用级访问令牌校验（auth_mode=token）
	if route.AuthMode == consts.AppAuthToken {
		provided := strings.TrimSpace(r.Header.Get("X-Fndeck-Token"))
		if provided == "" {
			authHdr := strings.TrimSpace(r.Header.Get("Authorization"))
			if strings.HasPrefix(strings.ToLower(authHdr), "bearer ") {
				provided = strings.TrimSpace(authHdr[len("Bearer "):])
			}
		}
		if provided == "" || crypto.SHA256Hex(provided) != strings.TrimSpace(route.AccessTokenHash) {
			writeEdgeJSON(w, http.StatusUnauthorized, "该应用已开启访问保护，请提供有效访问令牌")
			return
		}
	}

	// 3. 静态站点优先直出（本地内存 LRU 缓存命中 0 回源，未命中向 Hub 回源一次后缓存）
	hasBackend := route.ActiveReleaseID > 0
	isWS := strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket")
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !isWS {
		if ent, hit := MatchStaticEntry(route.StaticSite, hasBackend, r.URL.Path); hit {
			if route.StaticBlock != nil {
				writeEdgeJSON(w, route.StaticBlock.HTTPStatus, route.StaticBlock.Message)
				return
			}
			started := time.Now()
			data, err := s.loadStaticBlob(r.Context(), route.AppID, ent.StorageKey)
			if err != nil {
				writeEdgeJSON(w, http.StatusBadGateway, "读取静态站点文件失败")
				return
			}
			w.Header().Set("Content-Type", ent.ContentType)
			w.Header().Add("Vary", "Host")
			if strings.Contains(strings.ToLower(ent.ContentType), "text/html") {
				w.Header().Set("Cache-Control", "no-cache")
			} else {
				w.Header().Set("Cache-Control", "public, max-age=3600")
			}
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
			return
		}
	}

	if !hasBackend {
		writeEdgeJSON(w, http.StatusNotFound, "应用尚未发布后端版本，且目标静态页面不存在")
		return
	}
	if route.FnBlock != nil {
		writeEdgeJSON(w, route.FnBlock.HTTPStatus, route.FnBlock.Message)
		return
	}

	nodeInfo, hasNode := s.store.LookupNode(route.AssignedNodeUID)
	if !hasNode || route.AssignedNodeUID == "" {
		writeEdgeJSON(w, http.StatusServiceUnavailable, "应用尚未分配可用执行节点")
		return
	}

	started := time.Now()
	cw := &edgeCountingWriter{ResponseWriter: w}
	proxyStatus := http.StatusOK

	// 4. 优先 K3s 直连入口，其次本地已建立的 Agent 数据隧道，最后兜底转发给持有隧道的同网其他 Gateway
	if strings.TrimSpace(nodeInfo.DirectIngressURL) != "" {
		proxyStatus = s.proxyDirect(cw, r, nodeInfo.DirectIngressURL, route)
	} else if s.agentHub.HasLocalSession(route.AssignedNodeUID) {
		if nodeInfo.DriverType == consts.DriverDocker {
			if healErr := s.ensureDockerHosted(r.Context(), route.AppID, route.AssignedNodeUID); healErr != nil {
				writeEdgeJSON(w, http.StatusBadGateway, "节点重连自愈恢复应用失败："+healErr.Error())
				return
			}
		}
		proxyStatus = s.proxyLocalTunnel(cw, r, route, clientIP)
	} else if peerURL := s.store.LookupPeerGateway(route.AssignedNodeUID); peerURL != "" && strings.TrimSpace(r.Header.Get(tunnel.HeaderPeerHop)) == "" {
		proxyStatus = s.proxyPeerGateway(cw, r, peerURL, route.AssignedNodeUID)
	} else {
		writeEdgeJSON(w, http.StatusServiceUnavailable, "目标算力节点尚未连入边缘网关，请稍后重试")
		return
	}

	elapsed := time.Since(started)
	if s.reporter != nil {
		s.reporter.RecordRequest(route, telemetry.CategoryFn, r.Method, r.URL.Path, proxyStatus,
			float64(elapsed.Microseconds())/1000.0, cw.bytesWritten, elapsed.Seconds())
	}
}

func (s *Server) loadStaticBlob(ctx context.Context, appID int64, storageKey string) ([]byte, error) {
	cacheKey := fmt.Sprintf("%d:%s", appID, storageKey)
	if blob, ok := s.store.GetStaticBlob(cacheKey); ok {
		return blob, nil
	}
	if s.hubClient == nil {
		return nil, fmt.Errorf("未连接 Hub 回源通道")
	}
	fetchCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	data, err := s.hubClient.FetchStaticAsset(fetchCtx, appID, storageKey)
	if err != nil {
		return nil, err
	}
	s.store.PutStaticBlob(cacheKey, data)
	return data, nil
}

func (s *Server) proxyDirect(cw *edgeCountingWriter, r *http.Request, ingressURL string, route *tunnel.EdgeAppRoute) int {
	parsed, err := url.Parse(ingressURL)
	if err != nil {
		writeEdgeJSON(cw, http.StatusBadGateway, "节点直连入口配置不合法")
		return http.StatusBadGateway
	}
	proxyStatus := http.StatusOK
	proxy := httputil.NewSingleHostReverseProxy(parsed)
	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origDirector(req)
		req.Host = route.AppSlug + "-" + route.WorkspaceSlug + "." + s.store.BaseDomain()
	}
	proxy.FlushInterval = -1
	proxy.ModifyResponse = func(resp *http.Response) error {
		proxyStatus = resp.StatusCode
		resp.Header.Add("Vary", "Host")
		return nil
	}
	proxy.ErrorHandler = func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
		proxyStatus = http.StatusBadGateway
		writeEdgeJSON(rw, http.StatusBadGateway, "直连入口响应失败")
	}
	proxy.ServeHTTP(cw, r)
	return proxyStatus
}

func (s *Server) proxyLocalTunnel(cw *edgeCountingWriter, r *http.Request, route *tunnel.EdgeAppRoute, clientIP string) int {
	hdr := tunnel.ProxyHeader{
		AppID:         route.AppID,
		WorkspaceSlug: route.WorkspaceSlug,
		AppSlug:       route.AppSlug,
		ClientIP:      clientIP,
	}
	transport := &http.Transport{
		DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
			return s.agentHub.DialProxy(dialCtx, route.AssignedNodeUID, hdr)
		},
		ResponseHeaderTimeout: 30 * time.Second,
		DisableKeepAlives:     true,
	}
	proxyStatus := http.StatusOK
	proxy := &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = "http"
			req.URL.Host = route.AppSlug + "." + route.WorkspaceSlug + ".internal"
			req.Header.Set("X-Fndeck-Workspace", route.WorkspaceSlug)
			req.Header.Set("X-Fndeck-App", route.AppSlug)
			if clientIP != "" {
				req.Header.Set("X-Fndeck-Client-IP", clientIP)
			}
		},
		Transport:     transport,
		FlushInterval: -1,
		ModifyResponse: func(resp *http.Response) error {
			proxyStatus = resp.StatusCode
			resp.Header.Add("Vary", "Host")
			return nil
		},
		ErrorHandler: func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
			proxyStatus = http.StatusBadGateway
			writeEdgeJSON(rw, http.StatusBadGateway, "上游应用实例唤醒或响应失败")
		},
	}
	proxy.ServeHTTP(cw, r)
	return proxyStatus
}

func (s *Server) proxyPeerGateway(cw *edgeCountingWriter, r *http.Request, peerURL, nodeUID string) int {
	parsed, err := url.Parse(peerURL)
	if err != nil {
		writeEdgeJSON(cw, http.StatusBadGateway, "相邻边缘网关地址不合法")
		return http.StatusBadGateway
	}
	origHost := r.Host
	proxyStatus := http.StatusOK
	proxy := httputil.NewSingleHostReverseProxy(parsed)
	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origDirector(req)
		req.Host = origHost
		req.Header.Set(tunnel.HeaderPeerHop, "1")
	}
	proxy.FlushInterval = -1
	proxy.ModifyResponse = func(resp *http.Response) error {
		proxyStatus = resp.StatusCode
		return nil
	}
	proxy.ErrorHandler = func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
		proxyStatus = http.StatusBadGateway
		writeEdgeJSON(rw, http.StatusBadGateway, "跨边缘网关兜底转发失败")
	}
	proxy.ServeHTTP(cw, r)
	return proxyStatus
}

type edgeCountingWriter struct {
	http.ResponseWriter
	bytesWritten int64
}

func (c *edgeCountingWriter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.bytesWritten += int64(n)
	return n, err
}

func (c *edgeCountingWriter) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (c *edgeCountingWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := c.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, http.ErrNotSupported
}

func writeEdgeJSON(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"code":    status,
		"message": msg,
	})
}
