package gateway

import (
	"context"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/net/ghttp"

	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// proxyLocalTunnel 通过 Hub 本机持有的 yamux 加密隧道将应用流量透明代理至目标算力节点 Agent。
func (g *Gateway) proxyLocalTunnel(
	r *ghttp.Request,
	cw *CountingResponseWriter,
	targetNode *entity.Nodes,
	ws *entity.Workspaces,
	appRec *entity.Apps,
	targetPort int,
	clientIP string,
	startedAt time.Time,
	onFirstResponse func(),
) {
	_, explicitInst := ExtractTargetInstance(r.Request)
	stickyVal := ""
	if appRec.RoutingStrategy == "consistent_hash" {
		stickyVal = ExtractStickyKey(appRec.StickyKey, r.Request, clientIP)
	}
	hdr := tunnel.ProxyHeader{
		AppID:         appRec.Id,
		WorkspaceSlug: ws.Slug,
		AppSlug:       appRec.Slug,
		ClientIP:      clientIP,
		InstanceID:    explicitInst,
		StickyKey:     stickyVal,
		TargetPort:    targetPort,
	}
	transport := &http.Transport{
		DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
			return g.hub.DialProxy(dialCtx, targetNode.NodeUid, hdr)
		},
		ResponseHeaderTimeout: 30 * time.Second,
		DisableKeepAlives:     true, // 单代理流对应单次请求/WebSocket 会话，避免复用流错配目标应用
	}
	origHost := r.Host
	proxyStatus := http.StatusOK
	proxy := &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = "http"
			req.URL.Host = appRec.Slug + "." + ws.Slug + ".internal"
			req.Header.Set("X-Fndeck-Workspace", ws.Slug)
			req.Header.Set("X-Fndeck-App", appRec.Slug)
			if clientIP != "" {
				req.Header.Set("X-Fndeck-Client-IP", clientIP)
			}
		},
		Transport:     transport,
		FlushInterval: -1, // 立即刷新，原生支持大模型 SSE 流式输出
		ModifyResponse: func(resp *http.Response) error {
			if onFirstResponse != nil {
				onFirstResponse()
			}
			proxyStatus = resp.StatusCode
			SanitizeTenantResponseHeaders(resp.StatusCode, resp.Header, origHost)
			// 上游成功响应（含 HTTP 200 与 WebSocket 101 升级）即表明实例已唤醒运行，立即刷新副本数提示供 list_apps 实时反映 running 状态
			if resp.StatusCode < http.StatusInternalServerError {
				g.hub.SetAppReplicasHint(appRec.Id, 1)
			}
			return nil
		},
		ErrorHandler: func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
			proxyStatus = http.StatusBadGateway
			rw.Header().Set("Content-Type", "application/json; charset=utf-8")
			rw.WriteHeader(http.StatusBadGateway)
			_, _ = rw.Write([]byte(`{"code":502,"message":"上游应用实例唤醒或响应失败"}`))
		},
	}
	proxy.ServeHTTP(cw, r.Request)
	// 在响应体完整写完后记录访问日志，确保出网字节数与总耗时准确用于费用归因。
	telemetry.Default().RecordGatewayRequest(
		telemetry.GatewayRequestRecord{
			UserID:      ws.OwnerUserId,
			WorkspaceID: ws.Id,
			AppID:       appRec.Id,
			Workspace:   ws.Slug,
			App:         appRec.Slug,
			Category:    telemetry.CategoryFn,
			Method:      r.Method,
			Path:        r.URL.Path,
			Status:      proxyStatus,
			LatencyMs:   float64(time.Since(startedAt).Microseconds()) / 1000.0,
			EgressBytes: cw.BytesWritten,
		},
	)
}

// proxyDirectIngress 优先直连 K3s/Knative Ingress 入口（减少隧道一跳开销）。
func (g *Gateway) proxyDirectIngress(r *ghttp.Request, rw *CountingResponseWriter, ingressURL string, ws *entity.Workspaces, appRec *entity.Apps, startedAt time.Time, onFirstResponse func()) {
	parsed, err := url.Parse(ingressURL)
	if err != nil {
		writeGatewayErr(r, http.StatusBadGateway, "节点直连入口配置不合法")
		return
	}
	wsSlug, appSlug := ws.Slug, appRec.Slug
	origHost := r.Host
	proxyStatus := http.StatusOK
	proxy := httputil.NewSingleHostReverseProxy(parsed)
	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origDirector(req)
		req.Host = appSlug + "-" + wsSlug + "." + BaseDomain()
	}
	proxy.FlushInterval = -1
	proxy.ModifyResponse = func(resp *http.Response) error {
		if onFirstResponse != nil {
			onFirstResponse()
		}
		proxyStatus = resp.StatusCode
		SanitizeTenantResponseHeaders(resp.StatusCode, resp.Header, origHost)
		return nil
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, req *http.Request, proxyErr error) {
		proxyStatus = http.StatusBadGateway
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"code":502,"message":"直连入口响应失败"}`))
	}
	proxy.ServeHTTP(rw, r.Request)
	telemetry.Default().RecordGatewayRequest(
		telemetry.GatewayRequestRecord{
			UserID:      ws.OwnerUserId,
			WorkspaceID: ws.Id,
			AppID:       appRec.Id,
			Workspace:   wsSlug,
			App:         appSlug,
			Category:    telemetry.CategoryFn,
			Method:      r.Method,
			Path:        r.URL.Path,
			Status:      proxyStatus,
			LatencyMs:   float64(time.Since(startedAt).Microseconds()) / 1000.0,
			EgressBytes: rw.BytesWritten,
		},
	)
}

// proxyToPeerHub 将未命中本机隧道的请求携带 HMAC 签名一跳透明转发至持有目标 Agent 隧道的同集群 Hub 副本。
func (g *Gateway) proxyToPeerHub(r *ghttp.Request, rw http.ResponseWriter, peerURL, nodeUID string, onFirstResponse func()) {
	parsed, err := url.Parse(peerURL)
	if err != nil {
		writeGatewayErr(r, http.StatusBadGateway, "同集群 Hub 节点地址配置不合法")
		return
	}
	origHost := r.Host
	proxy := httputil.NewSingleHostReverseProxy(parsed)
	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origDirector(req)
		// 保留原始泛域名 Host，让目标 Hub 的 HookBeforeServe 直接路由至本地隧道
		req.Host = origHost
		ts, sig := tunnel.SignPeerRequest(req.Method, req.URL.Path, nodeUID)
		req.Header.Set(tunnel.HeaderPeerHop, "1")
		req.Header.Set(tunnel.HeaderPeerTs, ts)
		req.Header.Set(tunnel.HeaderPeerSig, sig)
	}
	proxy.FlushInterval = -1
	proxy.ModifyResponse = func(resp *http.Response) error {
		if onFirstResponse != nil {
			onFirstResponse()
		}
		return nil
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, req *http.Request, proxyErr error) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"code":502,"message":"跨副本 Hub 转发请求失败"}`))
	}
	proxy.ServeHTTP(rw, r.Request)
}

func writeGatewayErr(r *ghttp.Request, status int, msg string) {
	r.Response.WriteHeader(status)
	r.Response.WriteJson(ghttp.DefaultHandlerResponse{
		Code:    gcode.CodeOperationFailed.Code(),
		Message: msg,
	})
}
