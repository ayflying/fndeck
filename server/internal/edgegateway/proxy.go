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
	w http.ResponseWriter,
	cw *gateway.CountingResponseWriter,
	r *http.Request,
	route *tunnel.EdgeAppRoute,
	target RouteTarget,
	nodeInfo tunnel.EdgeNodeInfo,
	clientIP string,
	peerVerified bool,
	isWS bool,
	onFirstResponse func(),
) (status int, wsEgress int64) {
	targetNodeUID := target.NodeUID
	if strings.TrimSpace(nodeInfo.DirectIngressURL) != "" {
		if isWS {
			targetHost := route.AppSlug + "-" + route.WorkspaceSlug + "." + s.store.BaseDomain()
			if st, eg, ok := proxyWebSocketHijack(w, r, r.Host, targetHost, nil, func(ctx context.Context) (net.Conn, error) {
				return dialDirectURL(ctx, nodeInfo.DirectIngressURL)
			}, onFirstResponse); ok {
				return st, eg
			}
		}
		return s.proxyDirect(cw, r, nodeInfo.DirectIngressURL, route, onFirstResponse), 0
	}
	if s.agentHub.HasLocalSession(targetNodeUID) {
		if nodeInfo.DriverType == consts.DriverDocker {
			if healErr := s.ensureDockerHosted(r.Context(), route.AppID, targetNodeUID); healErr != nil {
				writeEdgeJSON(cw, http.StatusBadGateway, "节点重连自愈恢复应用失败："+healErr.Error())
				return 0, 0
			}
		}
		targetPort, _ := tunnel.MatchPortRoute(route.PortRoutes, r.URL.Path)
		if isWS {
			hdr := tunnel.ProxyHeader{
				AppID:         route.AppID,
				WorkspaceSlug: route.WorkspaceSlug,
				AppSlug:       route.AppSlug,
				ClientIP:      clientIP,
				InstanceID:    target.InstanceID,
				StickyKey:     target.StickyKey,
				TargetPort:    targetPort,
			}
			extra := map[string]string{
				"X-Fndeck-Workspace": route.WorkspaceSlug,
				"X-Fndeck-App":       route.AppSlug,
				"X-Fndeck-Client-IP": clientIP,
			}
			targetHost := route.AppSlug + "." + route.WorkspaceSlug + ".internal"
			if st, eg, ok := proxyWebSocketHijack(w, r, r.Host, targetHost, extra, func(ctx context.Context) (net.Conn, error) {
				return s.agentHub.DialProxy(ctx, targetNodeUID, hdr)
			}, onFirstResponse); ok {
				return st, eg
			}
		}
		return s.proxyLocalTunnel(cw, r, route, target, targetPort, clientIP, onFirstResponse), 0
	}
	// 仅在尚未经过受信任跨网关跳转时允许一跳兜底转发，彻底杜绝环路。
	if !peerVerified {
		if peerURL := s.store.LookupPeerGateway(targetNodeUID); peerURL != "" {
			return s.proxyPeerGateway(cw, r, peerURL, targetNodeUID, clientIP, onFirstResponse), 0
		}
	}
	writeEdgeJSON(cw, http.StatusServiceUnavailable, "目标算力节点尚未连入边缘网关，请稍后重试")
	return 0, 0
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
	proxy := newPooledReverseProxy(parsed, sharedDirectTransport, nil, func(resp *http.Response) error {
		if onFirstResponse != nil {
			onFirstResponse()
		}
		proxyStatus = resp.StatusCode
		gateway.SanitizeTenantResponseHeaders(resp.StatusCode, resp.Header, origHost)
		return nil
	}, func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
		proxyStatus = http.StatusBadGateway
		writeEdgeJSON(rw, http.StatusBadGateway, "直连入口响应失败")
	})
	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origDirector(req)
		req.Host = route.AppSlug + "-" + route.WorkspaceSlug + "." + s.store.BaseDomain()
	}
	proxy.ServeHTTP(cw, r)
	return proxyStatus
}

func (s *Server) proxyLocalTunnel(cw *gateway.CountingResponseWriter, r *http.Request, route *tunnel.EdgeAppRoute, target RouteTarget, targetPort int, clientIP string, onFirstResponse func()) int {
	targetNodeUID := target.NodeUID
	hdr := tunnel.ProxyHeader{
		AppID:         route.AppID,
		WorkspaceSlug: route.WorkspaceSlug,
		AppSlug:       route.AppSlug,
		ClientIP:      clientIP,
		InstanceID:    target.InstanceID,
		StickyKey:     target.StickyKey,
		TargetPort:    targetPort,
	}
	var transport *http.Transport
	// 防止 HTTP Keep-Alive 连接池导致不同房间/粘性键串容器，或同容器不同端口复用串流：
	// - 显式指定 InstanceID 时按 (node, app, port, instance) 隔离连接池；
	// - 多副本应用带 StickyKey 粘性路由时为本次请求使用轻量无复用 yamux 流（内存级建流，确保 100% 精准路由）；
	// - 普通无粘性或单副本应用按 (node, app, port) 复用连接池以压低延迟与 GC。
	multiReplicaSticky := hdr.StickyKey != "" && hdr.InstanceID == "" &&
		(target.Backend == nil || target.Backend.MaxReplicas > 1 || target.Backend.ReadyReplicas > 1)
	if multiReplicaSticky {
		transport = &http.Transport{
			DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
				return s.agentHub.DialProxy(dialCtx, targetNodeUID, hdr)
			},
			ResponseHeaderTimeout: 30 * time.Second,
			DisableKeepAlives:     true,
		}
	} else {
		trKey := fmt.Sprintf("%s:%d:p%d", targetNodeUID, route.AppID, targetPort)
		if hdr.InstanceID != "" {
			trKey = fmt.Sprintf("%s:%d:p%d:inst:%s", targetNodeUID, route.AppID, targetPort, hdr.InstanceID)
		}
		transport = s.tunnelTrPool.get(trKey, func(dialCtx context.Context, _, _ string) (net.Conn, error) {
			// 每次拨号使用外层上下文携带的实时 clientIP（短请求复用 Transport 结构但按需封装 ProxyHeader）
			curHdr := hdr
			if ip, ok := dialCtx.Value(ctxKeyClientIP{}).(string); ok && ip != "" {
				curHdr.ClientIP = ip
			}
			return s.agentHub.DialProxy(dialCtx, targetNodeUID, curHdr)
		})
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
		BufferPool:    edgeBufferPool,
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
	reqWithIP := r.WithContext(context.WithValue(r.Context(), ctxKeyClientIP{}, clientIP))
	proxy.ServeHTTP(cw, reqWithIP)
	return proxyStatus
}

type ctxKeyClientIP struct{}

func (s *Server) proxyPeerGateway(cw *gateway.CountingResponseWriter, r *http.Request, peerURL, nodeUID, clientIP string, onFirstResponse func()) int {
	parsed, err := url.Parse(peerURL)
	if err != nil {
		writeEdgeJSON(cw, http.StatusBadGateway, "相邻边缘网关地址不合法")
		return http.StatusBadGateway
	}
	origHost := r.Host
	peerSecret := s.store.PeerSecret()
	proxyStatus := http.StatusOK
	proxy := newPooledReverseProxy(parsed, sharedDirectTransport, nil, func(resp *http.Response) error {
		if onFirstResponse != nil {
			onFirstResponse()
		}
		proxyStatus = resp.StatusCode
		gateway.SanitizeTenantResponseHeaders(resp.StatusCode, resp.Header, origHost)
		return nil
	}, func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
		proxyStatus = http.StatusBadGateway
		writeEdgeJSON(rw, http.StatusBadGateway, "跨边缘网关兜底转发失败")
	})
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
	proxy.ServeHTTP(cw, r)
	return proxyStatus
}
