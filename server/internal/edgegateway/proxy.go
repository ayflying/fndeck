package edgegateway

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/gateway"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// dispatchUpstream 按“节点直连 Ingress → 本地 Agent 数据隧道 → 相邻健康边缘网关一跳兜底”顺序分发上游流量。
// 返回 0 表示未能分发且已直接向客户端写回 502/503 错误响应。
func (s *Server) dispatchUpstream(
	cw *gateway.CountingResponseWriter,
	r *http.Request,
	route *tunnel.EdgeAppRoute,
	nodeInfo tunnel.EdgeNodeInfo,
	clientIP string,
	peerVerified bool,
	onFirstResponse func(),
) int {
	if strings.TrimSpace(nodeInfo.DirectIngressURL) != "" {
		return s.proxyDirect(cw, r, nodeInfo.DirectIngressURL, route, onFirstResponse)
	}
	if s.agentHub.HasLocalSession(route.AssignedNodeUID) {
		if nodeInfo.DriverType == consts.DriverDocker {
			if healErr := s.ensureDockerHosted(r.Context(), route.AppID, route.AssignedNodeUID); healErr != nil {
				writeEdgeJSON(cw, http.StatusBadGateway, "节点重连自愈恢复应用失败："+healErr.Error())
				return 0
			}
		}
		return s.proxyLocalTunnel(cw, r, route, clientIP, onFirstResponse)
	}
	// 仅在尚未经过受信任跨网关跳转时允许一跳兜底转发，彻底杜绝环路。
	if !peerVerified {
		if peerURL := s.store.LookupPeerGateway(route.AssignedNodeUID); peerURL != "" {
			return s.proxyPeerGateway(cw, r, peerURL, route.AssignedNodeUID, clientIP, onFirstResponse)
		}
	}
	writeEdgeJSON(cw, http.StatusServiceUnavailable, "目标算力节点尚未连入边缘网关，请稍后重试")
	return 0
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

// ensureDockerHosted 使用 singleflight 合并并发首包自愈请求，
// 当 Docker 算力节点重启连入边缘网关后，仅触发一次 Hub 重下发活跃版本即可唤醒服务。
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

// loadStaticBlob 优先命中本地 LRU 内存缓存；未命中时经 singleflight 合并并发回源，
// 避免热点静态资源（如 index.html / 主 bundle.js）在缓存失效瞬间并发击穿 Hub。
func (s *Server) loadStaticBlob(ctx context.Context, appID int64, storageKey string) ([]byte, error) {
	cacheKey := fmt.Sprintf("%d:%s", appID, storageKey)
	if blob, ok := s.store.GetStaticBlob(cacheKey); ok {
		return blob, nil
	}
	if s.hubClient == nil {
		return nil, fmt.Errorf("未连接 Hub 回源通道")
	}
	v, err, _ := s.staticGroup.Do(cacheKey, func() (any, error) {
		if blob, ok := s.store.GetStaticBlob(cacheKey); ok {
			return blob, nil
		}
		fetchCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		data, fErr := s.hubClient.FetchStaticAsset(fetchCtx, appID, storageKey)
		if fErr != nil {
			return nil, fErr
		}
		s.store.PutStaticBlob(cacheKey, data)
		return data, nil
	})
	if err != nil {
		return nil, err
	}
	return v.([]byte), nil
}

func (s *Server) proxyDirect(cw *gateway.CountingResponseWriter, r *http.Request, ingressURL string, route *tunnel.EdgeAppRoute, onFirstResponse func()) int {
	parsed, err := url.Parse(ingressURL)
	if err != nil {
		writeEdgeJSON(cw, http.StatusBadGateway, "节点直连入口配置不合法")
		return http.StatusBadGateway
	}
	origHost := r.Host
	proxyStatus := http.StatusOK
	proxy := httputil.NewSingleHostReverseProxy(parsed)
	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origDirector(req)
		req.Host = route.AppSlug + "-" + route.WorkspaceSlug + "." + s.store.BaseDomain()
	}
	proxy.FlushInterval = -1
	proxy.ModifyResponse = func(resp *http.Response) error {
		if onFirstResponse != nil {
			onFirstResponse()
		}
		proxyStatus = resp.StatusCode
		gateway.SanitizeTenantResponseHeaders(resp.StatusCode, resp.Header, origHost)
		return nil
	}
	proxy.ErrorHandler = func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
		proxyStatus = http.StatusBadGateway
		writeEdgeJSON(rw, http.StatusBadGateway, "直连入口响应失败")
	}
	proxy.ServeHTTP(cw, r)
	return proxyStatus
}

func (s *Server) proxyLocalTunnel(cw *gateway.CountingResponseWriter, r *http.Request, route *tunnel.EdgeAppRoute, clientIP string, onFirstResponse func()) int {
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
		DisableKeepAlives:     true, // 单代理流绑定单次 HTTP/WebSocket 会话，严禁复用错配应用
	}
	origHost := r.Host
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
		FlushInterval: -1, // 立即刷新，原生兼容 SSE 大模型流式输出
		ModifyResponse: func(resp *http.Response) error {
			if onFirstResponse != nil {
				onFirstResponse()
			}
			proxyStatus = resp.StatusCode
			gateway.SanitizeTenantResponseHeaders(resp.StatusCode, resp.Header, origHost)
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

func (s *Server) proxyPeerGateway(cw *gateway.CountingResponseWriter, r *http.Request, peerURL, nodeUID, clientIP string, onFirstResponse func()) int {
	parsed, err := url.Parse(peerURL)
	if err != nil {
		writeEdgeJSON(cw, http.StatusBadGateway, "相邻边缘网关地址不合法")
		return http.StatusBadGateway
	}
	origHost := r.Host
	peerSecret := s.store.PeerSecret()
	proxyStatus := http.StatusOK
	proxy := httputil.NewSingleHostReverseProxy(parsed)
	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origDirector(req)
		req.Host = origHost
		req.Header.Set(tunnel.HeaderPeerHop, "1")
		if peerSecret != "" {
			ts, sig := tunnel.SignPeerRequestWithSecret(peerSecret, req.Method, req.URL.Path, nodeUID)
			req.Header.Set(tunnel.HeaderPeerTs, ts)
			req.Header.Set(tunnel.HeaderPeerSig, sig)
		}
		if clientIP != "" {
			req.Header.Set("X-Fndeck-Client-IP", clientIP)
		}
	}
	proxy.FlushInterval = -1
	proxy.ModifyResponse = func(resp *http.Response) error {
		if onFirstResponse != nil {
			onFirstResponse()
		}
		proxyStatus = resp.StatusCode
		gateway.SanitizeTenantResponseHeaders(resp.StatusCode, resp.Header, origHost)
		return nil
	}
	proxy.ErrorHandler = func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
		proxyStatus = http.StatusBadGateway
		writeEdgeJSON(rw, http.StatusBadGateway, "跨边缘网关兜底转发失败")
	}
	proxy.ServeHTTP(cw, r)
	return proxyStatus
}
