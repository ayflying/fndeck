// Package gateway 实现泛域名应用流量路由、按应用 QPS 限流、访问控制校验与隧道反向代理转发。
// 按职责拆分为多个短小聚焦文件：
// - gateway.go：入口钩子（all 模式全量入口 / control 模式纯安全防护）、静态直出、鉴权与计费编排；
// - domain_cache.go：自定义独立域名短 TTL 路由缓存；
// - proxy.go：本地加密隧道、K3s 直连 Ingress 与跨副本 Hub 透明代理；
// - subdomain.go / ratelimit.go / failover.go / cache_guard.go / http_helpers.go：各独立横切能力。
package gateway

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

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
	hub             *tunnel.Hub
	reconciler      AppReconciler
	mu              sync.Mutex
	limiters        map[int64]*appLimiter
	domainMu        sync.RWMutex
	domainCache     map[string]customDomainCacheEntry
	portRouteMu     sync.RWMutex
	portRouteCache  map[int64]portRouteCacheEntry
}

type portRouteCacheEntry struct {
	routes    []tunnel.PortRoute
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
		hub:            hub,
		limiters:       make(map[int64]*appLimiter),
		domainCache:    make(map[string]customDomainCacheEntry),
		portRouteCache: make(map[int64]portRouteCacheEntry),
	}
}

// loadReleasePortRoutes 按活跃发布版本 ID 短 TTL 缓存加载多端口路径规则（版本不可变，仅缓存 30 秒防内存无限增长）。
func (g *Gateway) loadReleasePortRoutes(ctx context.Context, releaseID int64) []tunnel.PortRoute {
	if releaseID <= 0 {
		return nil
	}
	now := time.Now()
	g.portRouteMu.RLock()
	if hit, ok := g.portRouteCache[releaseID]; ok && now.Before(hit.expiresAt) {
		g.portRouteMu.RUnlock()
		return hit.routes
	}
	g.portRouteMu.RUnlock()

	var rel *entity.AppReleases
	_ = dao.AppReleases.Ctx(ctx).
		Fields(dao.AppReleases.Columns().PortRoutesJson).
		Where(do.AppReleases{Id: releaseID}).
		Scan(&rel)
	var routes []tunnel.PortRoute
	if rel != nil {
		routes = tunnel.ParsePortRoutesJSON(rel.PortRoutesJson)
	}
	g.portRouteMu.Lock()
	if len(g.portRouteCache) > 2048 {
		g.portRouteCache = make(map[int64]portRouteCacheEntry)
	}
	g.portRouteCache[releaseID] = portRouteCacheEntry{
		routes:    routes,
		expiresAt: now.Add(30 * time.Second),
	}
	g.portRouteMu.Unlock()
	return routes
}

// BaseDomain 读取当前生效的泛域名后缀（热配置优先，其次环境变量，最后兜底 fn.local.test）。
func BaseDomain() string {
	return sysconfig.DefaultDomain()
}

// applyBaselineSecurity 执行最外层统一安全响应头注入与 IP 防护检查（all 模式与 control 纯中枢模式共用）。
// 返回 true 表示请求已被安全策略拦截并中止后续处理。
func (g *Gateway) applyBaselineSecurity(r *ghttp.Request) bool {
	// 统一附带安全基线响应头（不强制覆盖 X-Frame-Options 以兼容用户自建应用内嵌）
	r.Response.Header().Set("X-Content-Type-Options", "nosniff")
	r.Response.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")

	// 最外层安全防护：真实 IP 提取、黑白名单、全网联防临时封禁、敏感扫描路径拦截与单 IP 分布式限流
	if _, dec := secguard.CheckRequest(r.Context(), r.Request); dec != nil {
		writeGatewayErr(r, dec.HTTPStatus, dec.Message)
		r.ExitAll()
		return true
	}
	return false
}

// applyControlPlaneCacheGuard 为平台控制面与控制台页面补充防串缓存头。
func applyControlPlaneCacheGuard(r *ghttp.Request) {
	EnsureVaryHost(r.Response.Header())
	if r.URL.Path == "/" || r.URL.Path == "/index.html" {
		r.Response.Header().Set("Cache-Control", "private, no-cache, must-revalidate")
	}
}

// HookControlSecurity 用于 FNDECK_ROLE=control 纯中枢总控模式：
// 关闭公网泛域名与自定义域名业务流量转发，但仍保留最外层 IP 黑白名单、CC 联防封禁、扫描探测拦截与控制面防串缓存保护。
func (g *Gateway) HookControlSecurity(r *ghttp.Request) {
	if g.applyBaselineSecurity(r) {
		return
	}
	applyControlPlaneCacheGuard(r)
}

// HookBeforeServe 挂载在 all 模式的 GoFrame HookBeforeServe 阶段（优先于静态文件托管与普通路由），
// 识别 <app>-<ws>.<base_domain> 单级泛域名（兼容旧版 <app>.<ws>.<base_domain>）或 app_domains 自定义独立域名并由应用网关接管，
// 防止应用根路径 `/` 或任意静态同名路径被 Vue 控制台的 index.html 劫持。
func (g *Gateway) HookBeforeServe(r *ghttp.Request) {
	if g.applyBaselineSecurity(r) {
		return
	}
	// 剥离外部客户端可能伪造的平台内部头（X-Fndeck-Workspace / X-Fndeck-Custom-Domain 等），再由网关权威写入。
	StripExternalInternalHeaders(r.Request)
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
	applyControlPlaneCacheGuard(r)
}

func (g *Gateway) serveAppRequest(r *ghttp.Request, wsSlug, appSlug string) {
	ctx := r.Context()

	var ws *entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Slug: wsSlug}).Scan(&ws); err != nil || ws == nil {
		secguard.RecordAnomaly(ctx, secguard.ExtractRealClientIP(r.Request), "subdomain_404", 2)
		writeGatewayErr(r, http.StatusNotFound, "工作空间不存在")
		return
	}
	var appRec *entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{WorkspaceId: ws.Id, Slug: appSlug}).Scan(&appRec); err != nil || appRec == nil {
		secguard.RecordAnomaly(ctx, secguard.ExtractRealClientIP(r.Request), "subdomain_404", 2)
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

	// 2. 应用级访问控制校验（auth_mode=token 时支持 X-Fndeck-Token 或 Authorization Bearer）
	if appRec.AuthMode == consts.AppAuthToken {
		provided := ExtractAppAccessToken(r.Request)
		if provided == "" || crypto.SHA256Hex(provided) != strings.TrimSpace(appRec.AccessTokenHash) {
			writeGatewayErr(r, http.StatusUnauthorized, "该应用已开启访问保护，请提供有效访问令牌")
			return
		}
	}

	// 2.2 前端静态网页托管优先匹配（命中静态文件直接返回；未命中则按发版程序路径端口映射或主端口转发）
	hasBackend := appRec.ActiveReleaseId > 0
	var portRoutes []tunnel.PortRoute
	if hasBackend && appRec.Mode == consts.AppModeImage {
		portRoutes = g.loadReleasePortRoutes(ctx, appRec.ActiveReleaseId)
	}
	if !peerVerified {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && !IsWebSocketUpgradeRequest(r.Request) {
			if entry, data, hit := staticsite.New().ResolveForGateway(ctx, appRec.Id, hasBackend, r.URL.Path, portRoutes...); hit {
				if reason := billing.DefaultMeter().CheckAllowed(ctx, ws.OwnerUserId, appRec.Id, billing.CheckKindStaticRead); reason != nil {
					writeGatewayErr(r, reason.HTTPStatus, reason.Message)
					return
				}
				staticStarted := time.Now()
				r.Response.Header().Set("Content-Type", entry.ContentType)
				ApplyStaticSiteCacheHeaders(r.Response.Header(), entry.ContentType)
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
	cw := &CountingResponseWriter{ResponseWriter: r.Response.Writer}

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
		billing.DefaultMeter().RecordFunctionUsage(ctx, billMeta, 1, 0, 0, cw.BytesWritten)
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
	if !wasColdStart {
		beginActive()
	}
	targetPort, _ := tunnel.MatchPortRoute(portRoutes, r.URL.Path)
	g.proxyLocalTunnel(r, cw, targetNode, ws, appRec, targetPort, clientIP, startedAt, beginActive)
	recordBilling()
}
