package cmd

import (
	"context"
	"crypto/tls"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gcmd"

	"github.com/ayflying/fndeck/server/internal/consts"
	ctrlAdmin "github.com/ayflying/fndeck/server/internal/controller/admin"
	ctrlAlert "github.com/ayflying/fndeck/server/internal/controller/alert"
	ctrlApp "github.com/ayflying/fndeck/server/internal/controller/app"
	ctrlAuth "github.com/ayflying/fndeck/server/internal/controller/auth"
	ctrlBilling "github.com/ayflying/fndeck/server/internal/controller/billing"
	ctrlCloud "github.com/ayflying/fndeck/server/internal/controller/cloud"
	ctrlData "github.com/ayflying/fndeck/server/internal/controller/data"
	ctrlDataPool "github.com/ayflying/fndeck/server/internal/controller/datapool"
	ctrlNode "github.com/ayflying/fndeck/server/internal/controller/node"
	ctrlToken "github.com/ayflying/fndeck/server/internal/controller/token"
	ctrlWorkspace "github.com/ayflying/fndeck/server/internal/controller/workspace"
	"github.com/ayflying/fndeck/server/internal/gateway"
	"github.com/ayflying/fndeck/server/internal/mcp"
	"github.com/ayflying/fndeck/server/internal/service/alert"
	svcApp "github.com/ayflying/fndeck/server/internal/service/app"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	svcAuth "github.com/ayflying/fndeck/server/internal/service/auth"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	"github.com/ayflying/fndeck/server/internal/service/cronsched"
	"github.com/ayflying/fndeck/server/internal/service/datapool"
	"github.com/ayflying/fndeck/server/internal/service/domaintls"
	svcMiddleware "github.com/ayflying/fndeck/server/internal/service/middleware"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	svcNode "github.com/ayflying/fndeck/server/internal/service/node"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/service/staticsite"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// RegisterRoutes 统一装配 Hub 的泛域名网关、隧道入口、控制面 REST API、内置数据 API 与 MCP 服务。
func RegisterRoutes(s *ghttp.Server) {
	configureOpenAPI(s)

	var (
		middlewareSvc = svcMiddleware.New()
		nodeSvc       = svcNode.New()
		appSvc        = svcApp.New()
		artifactSvc   = artifact.New()
		tunnelHub     = tunnel.DefaultHub()
		gw            = gateway.New(tunnelHub)
		mcpSrv        = mcp.New()
		publicRoutes  = map[string]struct{}{
			"POST /api/v1/auth/register":          {},
			"POST /api/v1/auth/login":             {},
			"GET /api/v1/auth/config":             {},
			"GET /api/v1/auth/casdoor/authorize":  {},
			"POST /api/v1/auth/casdoor/callback":  {},
		}
	)

	// 绑定 Agent 握手鉴权、心跳更新、断线与重连自愈对账回调
	tunnelHub.SetCallbacks(
		nodeSvc.VerifyAgentCredentials,
		nodeSvc.OnAgentHeartbeat,
		nodeSvc.OnAgentDisconnect,
	)
	tunnelHub.SetConnectCallback(appSvc.ReconcileNodeOnConnect)
	gw.SetReconciler(appSvc)

	// 注册多副本 Hub 集群广播回调（热配置与缓存失效跨副本秒级同步）
	registerClusterHandlers(gw)

	// 最外层前置 Hook（早于静态文件服务）：识别 <app>.<ws>.<base_domain> 泛域名请求并透传至对应节点，
	// 防止泛域名根路径 `/` 或同名静态路径被 Vue 控制台的 index.html 拦截，其余放行给控制面与前端页。
	s.BindHookHandler("/*", ghttp.HookBeforeServe, gw.HookBeforeServe)

	// 健康检查接口（免鉴权），附带当前服务版本号、运行模式、存储后端与 OTLP 状态
	s.BindHandler("GET:/health", func(r *ghttp.Request) {
		r.Response.WriteJson(g.Map{
			"status":           "ok",
			"version":          consts.CurrentVersion(),
			"hub_mode":         tunnelHub.HubMode(),
			"kv_backend":       appdata.DefaultKVStore().Backend(),
			"artifact_backend": artifactSvc.Backend(),
			"otlp_enabled":     telemetry.Default().Enabled(),
		})
	})

	// OpenAPI/Redoc 文档包含完整控制面接口，仅允许具备 admin:write 权限的超级管理员访问。
	// 该中间件组覆盖 GoFrame 内置注册的 /swagger 页面及其下属资源路由。
	s.Group("/swagger", func(group *ghttp.RouterGroup) {
		group.Middleware(middlewareSvc.Auth, middlewareSvc.SuperAdmin)
	})

	// Agent 加密 WebSocket + yamux 长连接入口
	s.BindHandler("GET:/agent/connect", tunnelHub.HandleAgentConnect)

	// 多副本 Hub 内部跨节点控制指令转发入口（HMAC 签名校验）
	s.BindHandler("POST:/internal/peer/control", tunnelHub.HandlePeerControl)

	// Agent 短期签名代码包下载接口（仅校验 HMAC 签名与有效期）
	s.BindHandler("GET:/internal/artifacts/download", func(r *ghttp.Request) {
		relPath := strings.TrimSpace(r.Get("path").String())
		expires, _ := strconv.ParseInt(r.Get("expires").String(), 10, 64)
		sig := strings.TrimSpace(r.Get("sig").String())
		if !artifact.VerifyDownloadSignature(relPath, expires, sig) {
			r.Response.WriteHeader(http.StatusForbidden)
			r.Response.WriteJson(g.Map{"code": 403, "message": "代码包下载签名无效或已过期"})
			return
		}
		raw, err := artifactSvc.ReadBundle(relPath)
		if err != nil {
			r.Response.WriteHeader(http.StatusNotFound)
			r.Response.WriteJson(g.Map{"code": 404, "message": "代码包不存在"})
			return
		}
		r.Response.Header().Set("Content-Type", "application/gzip")
		r.Response.Write(raw)
	})

	// MCP / 大项目短效一次性部署归档直传入口（HMAC 签名校验，支持 .tar.gz 与 .zip）
	registerDeployUploadRoutes(s, artifactSvc)

	// 面向 AI 客户端的 MCP Streamable HTTP 端点（复用标准 Bearer JWT/PAT 认证）
	s.Group("/mcp", func(group *ghttp.RouterGroup) {
		group.Middleware(middlewareSvc.Auth)
		group.POST("/", mcpSrv.HandleHTTP)
	})

	// 面向迷你应用运行期的内置轻量数据 API（按 FNDECK_DATA_TOKEN 强隔离应用命名空间）
	s.Group("/data/v1", func(group *ghttp.RouterGroup) {
		group.Middleware(
			middlewareSvc.HandlerResponse,
			middlewareSvc.AppDataAuth,
		)
		group.Bind(ctrlData.NewV1())
	})
	// 注册应用云存储公开/签名直链与 /data/v1/files 运行期接口
	registerFileRoutes(s, middlewareSvc)

	// 用户上传头像公开只读访问入口（挂在 /api/v1 前缀下天然兼容开发代理与反向代理，不经过鉴权中间件）
	s.BindHandler("GET:/api/v1/auth/avatars/:filename", func(r *ghttp.Request) {
		raw, contentType, err := svcAuth.ReadAvatar(r.Context(), r.Get("filename").String())
		if err != nil {
			r.Response.WriteHeader(http.StatusNotFound)
			return
		}
		r.Response.Header().Set("Content-Type", contentType)
		r.Response.Header().Set("Cache-Control", "public, max-age=604800")
		r.Response.Header().Set("X-Content-Type-Options", "nosniff")
		r.Response.Write(raw)
	})

	// 官网公开套餐目录只读入口（免鉴权，仅返回公开且启用的包月套餐模板，供产品主页完整展示）
	s.BindHandler("GET:/api/v1/public/plans", func(r *ghttp.Request) {
		plans, err := billing.New().ListPlans(r.Context(), true)
		if err != nil {
			r.Response.WriteJson(ghttp.DefaultHandlerResponse{
				Code:    50,
				Message: "读取公开套餐列表失败",
			})
			return
		}
		r.Response.Header().Set("Cache-Control", "public, max-age=60")
		r.Response.WriteJson(ghttp.DefaultHandlerResponse{
			Code:    0,
			Message: "",
			Data: g.Map{
				"plans": plans,
			},
		})
	})

	// 官网公开站点展示配置只读入口（免鉴权，返回平台名称、ICP/公安备案号、底部版权与统计代码）
	s.BindHandler("GET:/api/v1/public/site", func(r *ghttp.Request) {
		r.Response.Header().Set("Cache-Control", "no-cache")
		r.Response.WriteJson(ghttp.DefaultHandlerResponse{
			Code:    0,
			Message: "",
			Data: g.Map{
				"site": sysconfig.CurrentPublicSiteInfo(),
			},
		})
	})

	// 平台控制面 REST API
	s.Group("/api/v1", func(group *ghttp.RouterGroup) {
		group.Middleware(
			middlewareSvc.HandlerResponse,
			middlewareSvc.AuthWithWhitelist(publicRoutes),
		)
		group.Bind(
			ctrlAuth.NewV1(),
			ctrlWorkspace.NewV1(),
			ctrlToken.NewV1(),
			ctrlNode.NewV1(),
			ctrlDataPool.NewV1(),
			ctrlApp.NewV1(),
			ctrlAdmin.NewV1(),
			ctrlBilling.NewV1(),
			ctrlAlert.NewV1(),
			ctrlCloud.NewV1(),
		)
	})

	// 若配置了 Vue 3 静态构建目录则自动挂载只读状态页
	if webDist := strings.TrimSpace(os.Getenv("FNDECK_WEB_DIST_DIR")); webDist != "" {
		if st, err := os.Stat(webDist); err == nil && st.IsDir() {
			s.SetServerRoot(webDist)
			s.SetIndexFiles([]string{"index.html"})
		}
	}
}

func registerClusterHandlers(gw *gateway.Gateway) {
	cfgSvc := sysconfig.New()
	clusterbus.RegisterHandler(clusterbus.TopicSysConfigReload, func(ctx context.Context, key string) {
		cfgSvc.ReloadKey(ctx, key)
	})
	clusterbus.RegisterHandler(clusterbus.TopicBillingInvalidateUser, func(_ context.Context, rawUserID string) {
		if uid, err := strconv.ParseInt(strings.TrimSpace(rawUserID), 10, 64); err == nil && uid > 0 {
			billing.DefaultMeter().InvalidateUserCacheLocal(uid)
		}
	})
	clusterbus.RegisterHandler(clusterbus.TopicStaticInvalidateApp, func(_ context.Context, rawAppID string) {
		if appID, err := strconv.ParseInt(strings.TrimSpace(rawAppID), 10, 64); err == nil && appID > 0 {
			staticsite.InvalidateAppCacheLocal(appID)
		}
	})
	clusterbus.RegisterHandler(clusterbus.TopicDomainInvalidate, func(_ context.Context, domain string) {
		gw.InvalidateDomainCache(domain)
		domaintls.InvalidateHost(domain)
		secguard.InvalidateSubdomainCacheLocal(domain)
	})
	clusterbus.RegisterHandler(clusterbus.TopicDataPoolInvalidate, func(_ context.Context, rawNodeID string) {
		nodeID, _ := strconv.ParseInt(strings.TrimSpace(rawNodeID), 10, 64)
		datapool.InvalidateCache(nodeID)
	})
	clusterbus.RegisterHandler(clusterbus.TopicMigrationInvalidate, func(_ context.Context, rawAppID string) {
		appID, _ := strconv.ParseInt(strings.TrimSpace(rawAppID), 10, 64)
		migrationguard.InvalidateLocal(appID)
	})
}

var (
	Main = gcmd.Command{
		Name:  "main",
		Usage: "main",
		Brief: "start fndeck hub http server",
		Func: func(ctx context.Context, parser *gcmd.Parser) (err error) {
			// 启动时从数据库热加载系统管理配置（OTLP、S3 与平台策略）
			sysconfig.New().Bootstrap(ctx)
			// 启动多副本集群事件广播订阅（配置热重载与缓存秒级失效）
			clusterbus.Start(ctx)
			// 启动分布式 Cron 定时任务调度循环（多副本下通过 Redis 防重）
			cronsched.Start(ctx)
			// 启动个人账号按量计费调度引擎（常驻巡检 + 存储采样 + 小时出账）
			billing.Start(ctx)
			// 启动时自动回退并解锁因上次 Hub 重启/异常退出而中断的跨节点池迁移任务
			svcApp.New().RecoverInterruptedMigrations(ctx)
			// 启动异常错误率主动告警巡检
			alert.StartMonitor(ctx)
			s := g.Server()
			RegisterRoutes(s)
			// 可选启用原生 SNI HTTPS 监听（配置 FNDECK_HTTPS_ADDR 如 :8443 时直接按自定义域名上传的证书完成 TLS 握手）
			if httpsAddr := strings.TrimSpace(os.Getenv("FNDECK_HTTPS_ADDR")); httpsAddr != "" {
				s.SetHTTPSAddr(httpsAddr)
				s.EnableHTTPS("", "", &tls.Config{
					MinVersion:     tls.VersionTLS12,
					GetCertificate: domaintls.GetCertificate,
				})
				g.Log().Infof(ctx, "已开启 Hub 原生 SNI HTTPS 监听: %s（支持自定义域名热加载证书）", httpsAddr)
			}
			s.Run()
			return nil
		},
	}
)
