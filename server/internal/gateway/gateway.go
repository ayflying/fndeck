// Package gateway 实现泛域名应用流量路由、按应用 QPS 限流、访问控制校验与隧道反向代理转发。
package gateway

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/net/ghttp"
	"golang.org/x/time/rate"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/service/staticsite"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// Gateway 负责识别泛域名与自定义独立域名请求，并将流量安全转发至对应节点（直连 Ingress 或加密隧道）。
type Gateway struct {
	hub         *tunnel.Hub
	reconciler  AppReconciler
	mu          sync.Mutex
	limiters    map[int64]*appLimiter
	domainMu    sync.RWMutex
	domainCache map[string]customDomainCacheEntry
}

type customDomainCacheEntry struct {
	appID     int64
	expiresAt time.Time
}

type appLimiter struct {
	qps     int
	limiter *rate.Limiter
}

// New 创建泛域名与自定义域名入口网关实例。
func New(hub *tunnel.Hub) *Gateway {
	if hub == nil {
		hub = tunnel.DefaultHub()
	}
	return &Gateway{
		hub:         hub,
		limiters:    make(map[int64]*appLimiter),
		domainCache: make(map[string]customDomainCacheEntry),
	}
}

// InvalidateDomainCache 清理单个自定义域名（或留空清理全部）的本地路由缓存（供多副本集群广播调用）。
func (g *Gateway) InvalidateDomainCache(domain string) {
	host := strings.ToLower(strings.TrimSpace(domain))
	g.domainMu.Lock()
	if host == "" {
		g.domainCache = make(map[string]customDomainCacheEntry)
	} else {
		delete(g.domainCache, host)
	}
	g.domainMu.Unlock()
}

// BaseDomain 读取当前生效的泛域名后缀（热配置优先，其次环境变量，最后兜底 fn.local.test）。
func BaseDomain() string {
	return sysconfig.DefaultDomain()
}

// HookBeforeServe 挂载在 GoFrame HookBeforeServe 阶段（优先于静态文件托管与普通路由），
// 识别 <app>-<ws>.<base_domain> 单级泛域名（兼容旧版 <app>.<ws>.<base_domain>）或 app_domains 自定义独立域名并由应用网关接管，
// 防止应用根路径 `/` 或任意静态同名路径被 Vue 控制台的 index.html 劫持。
func (g *Gateway) HookBeforeServe(r *ghttp.Request) {
	// 统一附带安全基线响应头（不强制覆盖 X-Frame-Options 以兼容用户自建应用内嵌）
	r.Response.Header().Set("X-Content-Type-Options", "nosniff")
	r.Response.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")

	// 最外层安全防护：真实 IP 提取、黑白名单、自动临时封禁、敏感扫描路径拦截与单 IP 分布式限流
	if _, dec := secguard.CheckRequest(r.Context(), r.Request); dec != nil {
		writeGatewayErr(r, dec.HTTPStatus, dec.Message)
		r.ExitAll()
		return
	}

	if prefix, matched := ExtractSubdomainPrefix(r.Host, BaseDomain()); matched && len(SplitSubdomainCandidates(prefix)) > 0 {
		g.serveSubdomainPrefix(r, prefix)
		r.ExitAll()
		return
	}
	if ws, appRec, customHost, matched := g.resolveCustomDomain(r.Context(), r.Host); matched {
		r.Request.Header.Set("X-Fndeck-Custom-Domain", customHost)
		g.serveResolvedApp(r, ws, appRec)
		r.ExitAll()
		return
	}
	// 非应用流量将落入平台控制面（Vue 控制台与 REST API）：
	// 统一附加 Vary: Host，并对控制台首页禁止共享反代缓存，防止前置 Nginx/CDN 将控制台与应用页面串缓存。
	ensureVaryHost(r.Response.Header())
	if r.URL.Path == "/" || r.URL.Path == "/index.html" {
		r.Response.Header().Set("Cache-Control", "private, no-cache, must-revalidate")
	}
}

// Middleware 兼容保留为标准中间件入口（非 Hook 场景可直接调用）。
func (g *Gateway) Middleware(r *ghttp.Request) {
	if prefix, matched := ExtractSubdomainPrefix(r.Host, BaseDomain()); matched && len(SplitSubdomainCandidates(prefix)) > 0 {
		g.serveSubdomainPrefix(r, prefix)
		r.Exit()
		return
	}
	if ws, appRec, customHost, matched := g.resolveCustomDomain(r.Context(), r.Host); matched {
		r.Request.Header.Set("X-Fndeck-Custom-Domain", customHost)
		g.serveResolvedApp(r, ws, appRec)
		r.Exit()
		return
	}
	r.Middleware.Next()
}

// resolveCustomDomain 匹配 app_domains 表中已启用的自定义独立域名（带 3 秒短 TTL 内存缓存降低热路径查库压力）。
func (g *Gateway) resolveCustomDomain(ctx context.Context, rawHost string) (*entity.Workspaces, *entity.Apps, string, bool) {
	host := strings.ToLower(strings.TrimSpace(rawHost))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "" || host == "localhost" || net.ParseIP(host) != nil {
		return nil, nil, "", false
	}
	// 不拦截平台自身泛域名根
	base := BaseDomain()
	if host == base {
		return nil, nil, "", false
	}

	var (
		appID  int64
		cached bool
		now    = time.Now()
	)
	g.domainMu.RLock()
	if ent, ok := g.domainCache[host]; ok && now.Before(ent.expiresAt) {
		appID = ent.appID
		cached = true
	}
	g.domainMu.RUnlock()

	if !cached {
		var dom *entity.AppDomains
		err := dao.AppDomains.Ctx(ctx).Where(do.AppDomains{Domain: host, Enabled: true}).Scan(&dom)
		if err == nil && dom != nil {
			appID = dom.AppId
		}
		g.domainMu.Lock()
		// 控制缓存体量上限，防止恶意随机 Host 撑爆内存
		if len(g.domainCache) > 4096 {
			g.domainCache = make(map[string]customDomainCacheEntry)
		}
		g.domainCache[host] = customDomainCacheEntry{
			appID:     appID,
			expiresAt: now.Add(3 * time.Second),
		}
		g.domainMu.Unlock()
	}

	if appID <= 0 {
		return nil, nil, "", false
	}

	var appRec *entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Scan(&appRec); err != nil || appRec == nil {
		return nil, nil, "", false
	}
	var ws *entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: appRec.WorkspaceId}).Scan(&ws); err != nil || ws == nil {
		return nil, nil, "", false
	}
	return ws, appRec, host, true
}

func (g *Gateway) serveAppRequest(r *ghttp.Request, wsSlug, appSlug string) {
	ctx := r.Context()

	var ws *entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Slug: wsSlug}).Scan(&ws); err != nil || ws == nil {
		secguard.RecordAnomaly(ctx, secguard.ExtractRealClientIP(r.Request), "subdomain_404", 1)
		writeGatewayErr(r, http.StatusNotFound, "工作空间不存在")
		return
	}
	var appRec *entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{WorkspaceId: ws.Id, Slug: appSlug}).Scan(&appRec); err != nil || appRec == nil {
		secguard.RecordAnomaly(ctx, secguard.ExtractRealClientIP(r.Request), "subdomain_404", 1)
		writeGatewayErr(r, http.StatusNotFound, "目标应用不存在")
		return
	}
	g.serveResolvedApp(r, ws, appRec)
}

func (g *Gateway) serveResolvedApp(r *ghttp.Request, ws *entity.Workspaces, appRec *entity.Apps) {
	ctx := r.Context()

	// 0. 跨节点池数据搬迁冻结窗口拦截（纯算力迁移不冻结可保持零停机；涉及 PG/Redis 搬迁时短暂返回 503 保数据完整）
	if migrationguard.IsAppMigratingStatus(appRec.Status) && migrationguard.IsAppDataFrozen(ctx, appRec.Id) {
		r.Response.Header().Set("Retry-After", "5")
		writeGatewayErr(r, http.StatusServiceUnavailable, migrationguard.MsgDataFrozen)
		return
	}

	// 1. 先解析目标执行节点并完成跨副本转发头 HMAC 真实验签，严禁在验签前信任外部传入的 X-Fndeck-Peer-* 头，
	// 防止外部伪造内部头跳过防刷配额（429）、欠费拦截（402）与限流校验。
	var targetNode *entity.Nodes
	if appRec.AssignedNodeId > 0 {
		_ = dao.Nodes.Ctx(ctx).Where(do.Nodes{Id: appRec.AssignedNodeId}).Scan(&targetNode)
	}
	peerVerified := false
	if targetNode != nil && strings.TrimSpace(r.Header.Get(tunnel.HeaderPeerHop)) != "" {
		peerVerified = tunnel.VerifyPeerRequest(r.Request, targetNode.NodeUid)
	}

	clientIP := secguard.ExtractRealClientIP(r.Request)
	if !peerVerified && !g.allowQPS(ctx, appRec.Id, appRec.RateLimitQps) {
		secguard.RecordAnomaly(ctx, clientIP, "app_qps_limit", 1)
		writeGatewayErr(r, http.StatusTooManyRequests, "请求频率超过该应用限流阈值")
		return
	}

	// 2. 应用级访问控制校验（auth_mode=token 时支持 Authorization Bearer 或 X-Fndeck-Token）
	if appRec.AuthMode == consts.AppAuthToken {
		provided := strings.TrimSpace(r.Header.Get("X-Fndeck-Token"))
		if provided == "" {
			authHdr := strings.TrimSpace(r.Header.Get("Authorization"))
			if strings.HasPrefix(strings.ToLower(authHdr), "bearer ") {
				provided = strings.TrimSpace(authHdr[len("Bearer "):])
			}
		}
		if provided == "" || crypto.SHA256Hex(provided) != strings.TrimSpace(appRec.AccessTokenHash) {
			writeGatewayErr(r, http.StatusUnauthorized, "该应用已开启访问保护，请提供有效访问令牌")
			return
		}
	}

	// 2.2 前端静态网页托管优先匹配（未发后端版本时 0 容器直出；已发后端版本时 /api/* 透传云函数，非 /api/* 优先静态且支持 SPA 回退）
	hasBackend := appRec.ActiveReleaseId > 0
	if !peerVerified {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !isWebSocketUpgradeRequest(r.Request) {
			if entry, data, hit := staticsite.New().ResolveForGateway(ctx, appRec.Id, hasBackend, r.URL.Path); hit {
				// 前端静态托管单独校验静态托管出网流量与欠费状态，避免与云函数调用限额互相误杀
				if reason := billing.DefaultMeter().CheckAllowed(ctx, ws.OwnerUserId, appRec.Id, billing.CheckKindStaticRead); reason != nil {
					writeGatewayErr(r, reason.HTTPStatus, reason.Message)
					return
				}
				staticStarted := time.Now()
				r.Response.Header().Set("Content-Type", entry.ContentType)
				applyStaticSiteCacheHeaders(r.Response.Header(), entry.ContentType)
				r.Response.WriteHeader(http.StatusOK)
				var written int64
				if r.Method == http.MethodGet {
					r.Response.Write(data)
					written = int64(len(data))
				}
				telemetry.Default().RecordGatewayRequest(
					telemetry.GatewayRequestRecord{
						UserID:      ws.OwnerUserId,
						WorkspaceID: ws.Id,
						AppID:       appRec.Id,
						Workspace:   ws.Slug,
						App:         appRec.Slug,
						Category:    telemetry.CategoryStatic,
						Method:      r.Method,
						Path:        r.URL.Path,
						Status:      http.StatusOK,
						LatencyMs:   float64(time.Since(staticStarted).Microseconds()) / 1000.0,
						EgressBytes: written,
					},
				)
				billing.DefaultMeter().RecordStaticUsage(ctx, &billing.AppOwnerMeta{
					AppID:       appRec.Id,
					WorkspaceID: ws.Id,
					OwnerUserID: ws.OwnerUserId,
					PoolID:      appRec.PoolId,
				}, 1, written)
				return
			}
		}
		if !hasBackend {
			writeGatewayErr(r, http.StatusNotFound, "应用尚未发布后端版本，且目标静态页面不存在")
			return
		}
		if reason := billing.DefaultMeter().CheckAllowed(ctx, ws.OwnerUserId, appRec.Id, billing.CheckKindFunction); reason != nil {
			writeGatewayErr(r, reason.HTTPStatus, reason.Message)
			return
		}
	}

	if targetNode == nil {
		if recovered, recErr := g.tryFailoverOnOffline(ctx, ws, appRec); recErr == nil && recovered != nil {
			targetNode = recovered
		} else {
			writeGatewayErr(r, http.StatusServiceUnavailable, "应用尚未分配可用执行节点")
			return
		}
	}

	// 2.5 按量计费上下文（仅入口 Hub 计量，跨副本转发不重复计费）
	var (
		billMeta       *billing.AppOwnerMeta
		wasColdStart   bool
		activeReplicas = 1
	)
	if !peerVerified {
		replicas, _ := g.hub.LookupAppReplicas(appRec.Id)
		if replicas > 1 {
			activeReplicas = replicas
		}
		// 冷启动并发闸门：当目标应用当前处于休眠（replicas <= 0）时，限制同节点池并发唤醒数与单 IP 唤醒频次，防批量冷启动打爆宿主机内存
		if replicas <= 0 {
			wasColdStart = true
			releaseSlot, csDec := secguard.AcquireColdStartSlot(ctx, appRec.PoolId, appRec.Id, clientIP)
			if csDec != nil {
				r.Response.Header().Set("Retry-After", "3")
				writeGatewayErr(r, csDec.HTTPStatus, csDec.Message)
				return
			}
			defer releaseSlot()
		}
		cpuCores, memMB, minScale := billing.ParseAppResources(appRec.ScaleConfigJson)
		billMeta = &billing.AppOwnerMeta{
			AppID:       appRec.Id,
			WorkspaceID: ws.Id,
			OwnerUserID: ws.OwnerUserId,
			PoolID:      appRec.PoolId,
			CPUCores:    cpuCores,
			MemoryMB:    memMB,
			MinScale:    minScale,
		}
	}

	// 3. 优先直连 K3s Ingress（减少一跳），否则走本地加密 yamux 隧道，或透明转发至持有该隧道的同集群 Hub 副本
	startedAt := time.Now()
	cw := &countingResponseWriter{ResponseWriter: r.Response.Writer}

	// 云函数算力（GBs）按“同应用并发去重活跃时长”计量，并剔除冷启动唤醒等待：
	//   - 温启动请求在容器/链路就绪后立即进入活跃窗口；
	//   - 冷启动请求推迟到上游首包响应（ModifyResponse，含 HTTP 200 / WebSocket 101）到达时才开始计入活跃窗口；
	//   - 同一容器同时服务多条 HTTP / WebSocket 并发连接时，仅按容器实际活跃并集计 1 份内存时长，不按连接数叠加。
	var (
		activeOnce    sync.Once
		releaseActive func(context.Context)
	)
	beginActive := func() {
		if billMeta == nil {
			return
		}
		activeOnce.Do(func() {
			releaseActive = billing.DefaultMeter().BeginAppActive(billMeta, activeReplicas)
		})
	}
	defer func() {
		if releaseActive != nil {
			releaseActive(ctx)
		}
	}()
	recordBilling := func() {
		if releaseActive != nil {
			releaseActive(ctx)
			releaseActive = nil
		}
		if billMeta == nil {
			return
		}
		billing.DefaultMeter().RecordFunctionUsage(ctx, billMeta, 1, 0, 0, cw.bytesWritten)
	}

	if targetNode.DirectIngressUrl != "" {
		if !wasColdStart {
			beginActive()
		}
		g.proxyDirectIngress(r, cw, targetNode.DirectIngressUrl, ws, appRec, startedAt, beginActive)
		recordBilling()
		return
	}
	if !g.hub.HasLocalSession(targetNode.NodeUid) {
		if !peerVerified {
			if peerURL := g.hub.FindNodeOwnerPeer(ctx, targetNode.NodeUid); peerURL != "" {
				if !wasColdStart {
					beginActive()
				}
				g.proxyToPeerHub(r, cw, peerURL, targetNode.NodeUid, beginActive)
				recordBilling()
				return
			}
			// 节点已确认离线：满足宽限期后自动故障转移至同节点池其他在线节点，避免服务中断
			if failoverNode, failErr := g.tryFailoverOnOffline(ctx, ws, appRec); failErr == nil && failoverNode != nil {
				targetNode = failoverNode
				if targetNode.DirectIngressUrl != "" {
					if !wasColdStart {
						beginActive()
					}
					g.proxyDirectIngress(r, cw, targetNode.DirectIngressUrl, ws, appRec, startedAt, beginActive)
					recordBilling()
					return
				}
				if !g.hub.HasLocalSession(targetNode.NodeUid) {
					if peerURL := g.hub.FindNodeOwnerPeer(ctx, targetNode.NodeUid); peerURL != "" {
						if !wasColdStart {
							beginActive()
						}
						g.proxyToPeerHub(r, cw, peerURL, targetNode.NodeUid, beginActive)
						recordBilling()
						return
					}
				}
			} else if failErr != nil {
				writeGatewayErr(r, http.StatusServiceUnavailable, failErr.Error())
				return
			}
		}
		if !g.hub.HasLocalSession(targetNode.NodeUid) {
			writeGatewayErr(r, http.StatusServiceUnavailable, "目标执行节点当前离线")
			return
		}
	}

	// 若 Docker 节点刚断电重启上线且内存尚未托管此应用，先自动重下发当前活跃版本再转发首包
	if healErr := g.ensureDockerNodeHosted(ctx, ws, appRec, targetNode); healErr != nil {
		writeGatewayErr(r, http.StatusBadGateway, "节点重连自愈恢复应用失败："+healErr.Error())
		return
	}

	hdr := tunnel.ProxyHeader{
		AppID:         appRec.Id,
		WorkspaceSlug: ws.Slug,
		AppSlug:       appRec.Slug,
		ClientIP:      clientIP,
	}
	transport := &http.Transport{
		DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
			return g.hub.DialProxy(dialCtx, targetNode.NodeUid, hdr)
		},
		ResponseHeaderTimeout: 30 * time.Second,
		DisableKeepAlives:     true, // 单代理流对应单次请求/WebSocket 会话，避免复用流错配目标应用
	}
	proxyStatus := http.StatusOK
	proxy := &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = "http"
			req.URL.Host = appRec.Slug + "." + ws.Slug + ".internal"
			req.Header.Set("X-Fndeck-Workspace", ws.Slug)
			req.Header.Set("X-Fndeck-App", appRec.Slug)
		},
		Transport:     transport,
		FlushInterval: -1, // 立即刷新，原生支持大模型 SSE 流式输出
		ModifyResponse: func(resp *http.Response) error {
			beginActive()
			proxyStatus = resp.StatusCode
			sanitizeMultiTenantCacheHeaders(resp.StatusCode, resp.Header)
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
	if !wasColdStart {
		beginActive()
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
			EgressBytes: cw.bytesWritten,
		},
	)
	recordBilling()
}

func (g *Gateway) proxyDirectIngress(r *ghttp.Request, rw *countingResponseWriter, ingressURL string, ws *entity.Workspaces, appRec *entity.Apps, startedAt time.Time, onFirstResponse func()) {
	parsed, err := url.Parse(ingressURL)
	if err != nil {
		writeGatewayErr(r, http.StatusBadGateway, "节点直连入口配置不合法")
		return
	}
	wsSlug, appSlug := ws.Slug, appRec.Slug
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
		sanitizeMultiTenantCacheHeaders(resp.StatusCode, resp.Header)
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
			EgressBytes: rw.bytesWritten,
		},
	)
}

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

// countingResponseWriter 统计网关实际写回客户端的响应体字节数，同时完整透传 Flusher 与 Hijacker 接口以兼容 SSE 和 WebSocket。
type countingResponseWriter struct {
	http.ResponseWriter
	bytesWritten int64
}

func (c *countingResponseWriter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.bytesWritten += int64(n)
	return n, err
}

func (c *countingResponseWriter) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (c *countingResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := c.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, http.ErrNotSupported
}

func writeGatewayErr(r *ghttp.Request, status int, msg string) {
	r.Response.WriteHeader(status)
	r.Response.WriteJson(ghttp.DefaultHandlerResponse{
		Code:    gcode.CodeOperationFailed.Code(),
		Message: msg,
	})
}

// isWebSocketUpgradeRequest 识别 RFC 6455 WebSocket 升级握手请求，
// 确保前后端混合托管开启 SPA 回退时，GET /ws 等实时长连接升级请求绝不被静态 index.html 拦截。
func isWebSocketUpgradeRequest(req *http.Request) bool {
	if req == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(req.Header.Get("Upgrade")), "websocket")
}
