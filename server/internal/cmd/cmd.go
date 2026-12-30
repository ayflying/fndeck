package cmd

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gcmd"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	ctrlAdmin "github.com/ayflying/fndeck/server/internal/controller/admin"
	ctrlAlert "github.com/ayflying/fndeck/server/internal/controller/alert"
	ctrlApp "github.com/ayflying/fndeck/server/internal/controller/app"
	ctrlAuth "github.com/ayflying/fndeck/server/internal/controller/auth"
	ctrlBilling "github.com/ayflying/fndeck/server/internal/controller/billing"
	ctrlCloud "github.com/ayflying/fndeck/server/internal/controller/cloud"
	ctrlData "github.com/ayflying/fndeck/server/internal/controller/data"
	ctrlDataPool "github.com/ayflying/fndeck/server/internal/controller/datapool"
	ctrlGateway "github.com/ayflying/fndeck/server/internal/controller/gateway"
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
	"github.com/ayflying/fndeck/server/internal/service/autoupdate"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	"github.com/ayflying/fndeck/server/internal/service/cronsched"
	"github.com/ayflying/fndeck/server/internal/service/datapool"
	"github.com/ayflying/fndeck/server/internal/service/dataproxy"
	"github.com/ayflying/fndeck/server/internal/service/domaintls"
	"github.com/ayflying/fndeck/server/internal/service/gatewaymgr"
	"github.com/ayflying/fndeck/server/internal/service/hubjoin"
	svcMiddleware "github.com/ayflying/fndeck/server/internal/service/middleware"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	svcNode "github.com/ayflying/fndeck/server/internal/service/node"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/service/staticsite"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// CurrentHubRole 解析当前 Hub 启动角色：默认 all（兼任入口，兼容单机）；control 为纯中枢总控（关闭泛域名业务入口）。
func CurrentHubRole() string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("FNDECK_ROLE"))) {
	case consts.HubRoleControl:
		return consts.HubRoleControl
	default:
		return consts.HubRoleAll
	}
}

// parseHubShutdownDrainSec 解析 Hub 收到停机信号后 /health 返回 503 的前置摘流排空等待秒数（默认 5 秒，范围 0~60）。
func parseHubShutdownDrainSec() int {
	raw := strings.TrimSpace(os.Getenv("FNDECK_HUB_SHUTDOWN_DRAIN_SEC"))
	if raw == "" {
		return 5
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 5
	}
	if n < 0 {
		return 0
	}
	if n > 60 {
		return 60
	}
	return n
}

// RegisterRoutes 统一装配 Hub 的泛域名网关、隧道入口、边缘网关调度中枢、控制面 REST API、内置数据 API 与 MCP 服务。
func RegisterRoutes(s *ghttp.Server) {
	configureOpenAPI(s)

	var (
		hubRole       = CurrentHubRole()
		middlewareSvc = svcMiddleware.New()
		nodeSvc       = svcNode.New()
		appSvc        = svcApp.New()
		artifactSvc   = artifact.New()
		tunnelHub     = tunnel.DefaultHub()
		gwHub         = tunnel.DefaultGatewayHub()
		gwMgr         = gatewaymgr.Default()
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

	// 绑定边缘网关中枢提供器与全网联防封禁广播钩子
	gwMgr.SetReconciler(appSvc)
	gwHub.SetProvider(gwMgr)
	secguard.SetSyncHooks("hub", gwHub.EnqueueBanBroadcast, gwHub.EnqueueUnbanBroadcast)

	// 绑定 Agent 握手鉴权、心跳更新（含跨节点多实例状态同步与数据节点就近代理用量回收）、断线与重连自愈对账回调
	billing.SetDataProxySyncHook(dataproxy.Default().ScheduleSync)
	tunnelHub.SetCallbacks(
		nodeSvc.VerifyAgentCredentials,
		func(ctx context.Context, nodeUID string, hb tunnel.HeartbeatPayload) {
			nodeSvc.OnAgentHeartbeat(ctx, nodeUID, hb)
			appSvc.OnNodeHeartbeatUpdateDeployments(ctx, nodeUID, hb)
			dataproxy.Default().OnAgentHeartbeat(ctx, nodeUID, hb)
		},
		nodeSvc.OnAgentDisconnect,
	)
	tunnelHub.SetConnectCallback(func(ctx context.Context, nodeUID string) {
		appSvc.ReconcileNodeOnConnect(ctx, nodeUID)
		gwHub.SyncAgentOnConnect(ctx, nodeUID)
		dataproxy.Default().OnAgentConnect(ctx, nodeUID)
	})
	tunnelHub.SetVersionCallback(autoupdate.NotifyAgentVersionObserved)
	gwHub.SetVersionCallback(autoupdate.NotifyGatewayVersionObserved)
	gw.SetReconciler(appSvc)

	// 注册多副本 Hub 集群广播回调（热配置与缓存失效跨副本秒级同步，同时触发边缘网关快照更新）
	registerClusterHandlers(gw, gwHub)

	// all 模式下挂载泛域名与自定义域名公网应用转发；
	// control 模式下关闭公网业务转发，但仍挂载轻量的安全基线与 IP 黑白名单/CC 联防/扫描探测拦截保护控制面入口。
	if hubRole == consts.HubRoleControl {
		s.BindHookHandler("/*", ghttp.HookBeforeServe, gw.HookControlSecurity)
	} else {
		s.BindHookHandler("/*", ghttp.HookBeforeServe, gw.HookBeforeServe)
	}

	// 健康检查接口（免鉴权），附带当前服务版本号、运行角色、集群模式、排空状态、在线边缘网关数、存储后端与 OTLP 排队水位
	s.BindHandler("GET:/health", func(r *ghttp.Request) {
		draining := autoupdate.IsHubDraining()
		statusText := "ok"
		if draining {
			statusText = "draining"
			r.Response.WriteHeader(http.StatusServiceUnavailable)
		}
		r.Response.WriteJson(g.Map{
			"status":           statusText,
			"draining":         draining,
			"version":          consts.CurrentVersion(),
			"commit":           consts.CurrentBuildCommit(),
			"role":             hubRole,
			"hub_mode":         tunnelHub.HubMode(),
			"online_gateways":  len(gwHub.OnlineGatewayUIDs()),
			"kv_backend":       appdata.DefaultKVStore().Backend(),
			"artifact_backend": artifactSvc.Backend(),
			"otlp_enabled":     telemetry.Default().Enabled(),
			"telemetry_queue":  telemetry.Default().QueueStats(),
			"control_traffic":  tunnel.SnapshotControlTrafficStats(),
		})
	})

	// OpenAPI/Redoc 文档包含完整控制面接口，仅允许具备 admin:write 权限的超级管理员访问。
	// 该中间件组覆盖 GoFrame 内置注册的 /swagger 页面及其下属资源路由。
	s.Group("/swagger", func(group *ghttp.RouterGroup) {
		group.Middleware(middlewareSvc.Auth, middlewareSvc.SuperAdmin)
	})

	// Agent 加密 WebSocket + yamux 长连接入口
	s.BindHandler("GET:/agent/connect", tunnelHub.HandleAgentConnect)

	// 纯边缘入口网关（fndeck-gateway）加密控制长连接入口
	s.BindHandler("GET:/gateway/connect", gwHub.HandleGatewayConnect)

	// 多副本 Hub 内部跨节点控制指令转发入口（HMAC 签名校验）
	s.BindHandler("POST:/internal/peer/control", tunnelHub.HandlePeerControl)
	s.BindHandler("POST:/internal/peer/gateway-control", gwHub.HandlePeerGatewayControl)

	// 新 Hub 副本一次性令牌自动入群引导接口（防爆破前置守卫 + Redis GETDEL 原子用完即焚）
	s.BindHandler("POST:/internal/cluster/join", func(r *ghttp.Request) {
		if _, dec := secguard.CheckTunnelAuthPrecheck(r.Context(), r.Request); dec != nil {
			r.Response.WriteHeader(dec.HTTPStatus)
			r.Response.WriteJson(g.Map{"error": dec.Message})
			return
		}
		var body struct {
			JoinToken string `json:"join_token"`
		}
		if err := r.Parse(&body); err != nil {
			r.Response.WriteHeader(http.StatusBadRequest)
			r.Response.WriteJson(g.Map{"error": "无效的入群引导请求体"})
			return
		}
		bundle, err := hubjoin.ExchangeJoinToken(r.Context(), body.JoinToken)
		if err != nil {
			secguard.RecordAuthFailure(r.Context(), r.Request, "hub_join_bad_token")
			r.Response.WriteHeader(http.StatusForbidden)
			r.Response.WriteJson(g.Map{"error": err.Error()})
			return
		}
		r.Response.WriteJson(g.Map{"bundle": bundle})
	})

	// Agent 短期签名代码包下载接口（防爆破前置拦截 + HMAC 签名与有效期校验）
	s.BindHandler("GET:/internal/artifacts/download", func(r *ghttp.Request) {
		if _, dec := secguard.CheckTunnelAuthPrecheck(r.Context(), r.Request); dec != nil {
			r.Response.WriteHeader(dec.HTTPStatus)
			r.Response.WriteJson(g.Map{"code": dec.HTTPStatus, "message": dec.Message})
			return
		}
		relPath := strings.TrimSpace(r.Get("path").String())
		expires, _ := strconv.ParseInt(r.Get("expires").String(), 10, 64)
		sig := strings.TrimSpace(r.Get("sig").String())
		if !artifact.VerifyDownloadSignature(relPath, expires, sig) {
			secguard.RecordAuthFailure(r.Context(), r.Request, "artifact_bad_sig")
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
		// 运行期多实例与四层端口自发现入口（供大厅/匹配服通过 FNDECK_DATA_TOKEN 读取本应用健康实例与 L4 入口）
		group.GET("/endpoints", func(r *ghttp.Request) {
			appID, err := appdata.MustDataAppID(r.Context())
			if err != nil {
				r.SetError(err)
				return
			}
			res, err := appSvc.BuildEndpointsByAppID(r.Context(), appID)
			if err != nil {
				r.SetError(err)
				return
			}
			r.Response.WriteJson(ghttp.DefaultHandlerResponse{
				Code: 0,
				Data: res,
			})
		})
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
			ctrlGateway.NewV1(),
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

func registerClusterHandlers(gw *gateway.Gateway, gwHub *tunnel.GatewayHub) {
	cfgSvc := sysconfig.New()
	clusterbus.RegisterHandler(clusterbus.TopicSysConfigReload, func(ctx context.Context, key string) {
		cfgSvc.ReloadKey(ctx, key)
		gwHub.ScheduleSnapshotBroadcast()
	})
	clusterbus.RegisterHandler(clusterbus.TopicBillingInvalidateUser, func(_ context.Context, rawUserID string) {
		if uid, err := strconv.ParseInt(strings.TrimSpace(rawUserID), 10, 64); err == nil && uid > 0 {
			billing.DefaultMeter().InvalidateUserCacheLocal(uid)
		}
		gwHub.ScheduleSnapshotBroadcast()
	})
	clusterbus.RegisterHandler(clusterbus.TopicStaticInvalidateApp, func(_ context.Context, rawAppID string) {
		if appID, err := strconv.ParseInt(strings.TrimSpace(rawAppID), 10, 64); err == nil && appID > 0 {
			staticsite.InvalidateAppCacheLocal(appID)
		}
		gwHub.ScheduleSnapshotBroadcast()
	})
	clusterbus.RegisterHandler(clusterbus.TopicDomainInvalidate, func(_ context.Context, domain string) {
		gw.InvalidateDomainCache(domain)
		domaintls.InvalidateHost(domain)
		secguard.InvalidateSubdomainCacheLocal(domain)
		gwHub.ScheduleSnapshotBroadcast()
	})
	clusterbus.RegisterHandler(clusterbus.TopicDataPoolInvalidate, func(_ context.Context, rawNodeID string) {
		nodeID, _ := strconv.ParseInt(strings.TrimSpace(rawNodeID), 10, 64)
		datapool.InvalidateCache(nodeID)
	})
	clusterbus.RegisterHandler(clusterbus.TopicMigrationInvalidate, func(_ context.Context, rawAppID string) {
		appID, _ := strconv.ParseInt(strings.TrimSpace(rawAppID), 10, 64)
		migrationguard.InvalidateLocal(appID)
		gwHub.ScheduleSnapshotBroadcast()
	})
	clusterbus.RegisterHandler(clusterbus.TopicDataTokenInvalidate, appdata.HandleDataTokenInvalidateEvent)
}

// registerNodeAutoUpdateHooks 为算力节点与边缘网关自更新装配「先排空（含 60s 长连接等待）→ 再重启 → 恢复后自动解除排空」零停机钩子。
func registerNodeAutoUpdateHooks() {
	nodeSvc := svcNode.New()
	appSvc := svcApp.New()
	gwMgr := gatewaymgr.Default()
	tunnelHub := tunnel.DefaultHub()
	gwHub := tunnel.DefaultGatewayHub()

	autoupdate.RegisterNodeUpgradeHooks(autoupdate.NodeUpgradeHooks{
		PrepareNode: func(ctx context.Context, nodeID int64, nodeUID, nodeName, reason string, cfg autoupdate.Config) (bool, bool, string, error) {
			var nodeRec *entity.Nodes
			if err := dao.Nodes.Ctx(ctx).Where(do.Nodes{Id: nodeID}).Scan(&nodeRec); err != nil {
				return false, false, "", gerror.Wrap(err, "查询待更新算力节点失败")
			}
			if nodeRec == nil {
				return false, false, "", nil
			}
			// 若节点已被管理员手动置为排空维护态，尊重人工决策，更新后不自动解除排空
			if nodeRec.Status == consts.NodeStatusDraining {
				return false, false, "节点已处于手动排空态，跳过自动排空并在更新后维持排空状态", nil
			}
			// 仅当同计算池存在其他在线且未排空的健康节点时执行自动排空驱逐；单节点池检查活跃长连接单副本保护
			peer, selErr := nodeSvc.SelectBestOnlineNode(ctx, nodeRec.PoolId, nodeRec.Id, true)
			if selErr != nil {
				return false, false, "", gerror.Wrap(selErr, "探测同池可用算力节点失败")
			}
			if peer == nil {
				if reason == "auto" && cfg.DeferSingleReplicaWhenBusy {
					if active := tunnelHub.NodeActiveConns(nodeRec.NodeUid); active > 0 {
						return false, true, fmt.Sprintf("单节点池当前仍有 %d 条活跃连接，已延后本次自动更新以避免中断在途服务", active), nil
					}
				}
				return false, false, "单节点池暂无其他同池在线算力节点，跳过排空驱逐直接原地更新", nil
			}
			drainedRec, _, drainErr := nodeSvc.SetNodeDrainingInternal(ctx, nodeRec.Id, true, "autoupdate:"+reason)
			if drainErr != nil {
				return false, false, "", drainErr
			}
			evicted, skipped, failed, _, evErr := appSvc.EvictAppsFromNodeWithOpts(ctx, drainedRec, 0, svcApp.EvictNodeOptions{
				LongConnDrainTimeout: time.Duration(cfg.LongConnDrainTimeoutSec) * time.Second,
			})
			if evErr != nil || failed > 0 {
				// 任一应用未能安全迁出时立刻回滚排空标记并中止 Agent 重启，防止在途业务中断
				_, _, _ = nodeSvc.SetNodeDrainingInternal(ctx, nodeRec.Id, false, "autoupdate_prepare_rollback")
				if evErr != nil {
					return false, false, "", evErr
				}
				return false, false, "", gerror.Newf("有 %d 个应用未能平滑迁出当前节点（已迁出 %d，跳过 %d），已自动恢复调度并中止本次重启", failed, evicted, skipped)
			}
			return true, false, fmt.Sprintf("已自动排空并零停机迁出 %d 个应用（跳过 %d 个，长连接排空上限 %ds）至同池健康节点", evicted, skipped, cfg.LongConnDrainTimeoutSec), nil
		},
		RestoreNode: func(ctx context.Context, nodeID int64, nodeUID, nodeName, reason string) error {
			_, _, err := nodeSvc.SetNodeDrainingInternal(ctx, nodeID, false, "autoupdate:"+reason)
			return err
		},
	})

	autoupdate.RegisterGatewayUpgradeHooks(autoupdate.GatewayUpgradeHooks{
		PrepareGateway: func(ctx context.Context, gatewayID int64, gatewayUID, gatewayName, reason string, cfg autoupdate.Config) (bool, bool, string, error) {
			var gwRec *entity.EdgeGateways
			if err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: gatewayID}).Scan(&gwRec); err != nil {
				return false, false, "", gerror.Wrap(err, "查询待更新边缘网关失败")
			}
			if gwRec == nil {
				return false, false, "", nil
			}
			if gwRec.Draining {
				return false, false, "边缘网关已处于手动排空态，跳过自动排空并在更新后维持排空状态", nil
			}

			// 统计其他在线且未排空的健康边缘网关数量
			var allGws []*entity.EdgeGateways
			_ = dao.EdgeGateways.Ctx(ctx).Scan(&allGws)
			otherHealthy := 0
			for _, gItem := range allGws {
				if gItem.Id == gwRec.Id || gItem.Draining {
					continue
				}
				if gwHub.IsOnline(gItem.GatewayUid) {
					otherHealthy++
				}
			}

			if otherHealthy == 0 {
				if reason == "auto" && cfg.DeferSingleReplicaWhenBusy {
					if activeLong := gwHub.GatewayActiveLongConns(gwRec.GatewayUid); activeLong > 0 {
						return false, true, fmt.Sprintf("当前为唯一在线边缘网关且仍有 %d 条活跃长连接，已延后本次自动更新", activeLong), nil
					}
				}
				return false, false, "当前仅 1 台在线边缘网关，跳过多活摘流直接原地更新", nil
			}

			// 多台边缘网关：先标记排空（/health 秒变 503），等前置 Nginx/LB 摘流后再等待活跃长连接自然归零（上限 cfg.LongConnDrainTimeoutSec）
			if _, err := gwMgr.SetDrainingInternal(ctx, gwRec.Id, true, "autoupdate:"+reason); err != nil {
				return false, false, "", err
			}
			preDrain := time.Duration(cfg.GatewayPreDrainSec) * time.Second
			if preDrain > 0 {
				g.Log().Infof(ctx, "边缘网关 %s (%s) 已进入排空（/health 返回 503），等待前置反代摘流 %s...", gatewayName, gatewayUID, preDrain)
				select {
				case <-ctx.Done():
					_, _ = gwMgr.SetDrainingInternal(context.Background(), gwRec.Id, false, "autoupdate_prepare_cancelled")
					return false, false, "", ctx.Err()
				case <-time.After(preDrain):
				}
			}
			longTimeout := time.Duration(cfg.LongConnDrainTimeoutSec) * time.Second
			if longTimeout > 0 {
				if cur := gwHub.GatewayActiveLongConns(gwRec.GatewayUid); cur > 0 {
					g.Log().Infof(ctx, "边缘网关 %s (%s) 摘流完成，仍有 %d 条活跃长连接，等待自然排空（上限 %s）...", gatewayName, gatewayUID, cur, longTimeout)
					deadline := time.Now().Add(longTimeout)
					ticker := time.NewTicker(2 * time.Second)
					defer ticker.Stop()
					for time.Now().Before(deadline) {
						select {
						case <-ctx.Done():
							_, _ = gwMgr.SetDrainingInternal(context.Background(), gwRec.Id, false, "autoupdate_prepare_cancelled")
							return false, false, "", ctx.Err()
						case <-ticker.C:
						}
						if gwHub.GatewayActiveLongConns(gwRec.GatewayUid) <= 0 {
							break
						}
					}
				}
			}
			return true, false, fmt.Sprintf("已完成边缘网关排空摘流（LB 缓冲 %ds，长连接排空上限 %ds，当前剩余长连接 %d）",
				cfg.GatewayPreDrainSec, cfg.LongConnDrainTimeoutSec, gwHub.GatewayActiveLongConns(gwRec.GatewayUid)), nil
		},
		RestoreGateway: func(ctx context.Context, gatewayID int64, gatewayUID, gatewayName, reason string) error {
			_, err := gwMgr.SetDrainingInternal(ctx, gatewayID, false, "autoupdate:"+reason)
			return err
		},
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
			// 启动纯 Docker 多节点跨机自动扩缩容巡检（高负载 15s 防抖扩容、低负载 5min 防抖排空回收）
			svcApp.New().StartCrossNodeAutoscaler(ctx)
			// 启动异常错误率主动告警巡检
			alert.StartMonitor(ctx)
			// 启动边缘网关路由快照低频兜底同步（每 30 秒，实时变更由事件防抖秒级触发）
			gatewaymgr.Default().StartPeriodicSync(ctx)
			// 启动数据节点 Agent 就近代理快照兜底同步（每 20 秒，内容无变化 0 字节跳过），并注册端点漂移/缺失自动自愈回调
			dataproxy.Default().SetAppRefreshHook(svcApp.New().RefreshAppDataEndpoints)
			dataproxy.Default().StartLoop(ctx)
			// 启动数据节点开机自愈恢复与低频健康巡检（每 60 秒自动感知断线/恢复，防止重启卡死部署状态）
			datapool.StartHealthMonitor(ctx)
			// 注册算力节点自动/手动更新前的自动排空驱逐与恢复调度钩子（多节点池升级 Agent 前先零停机迁走应用，恢复后自动解除排空）
			registerNodeAutoUpdateHooks()
			// 启动算力节点 Agent 与边缘网关自动更新后台巡检（金丝雀顺序滚动 + 冷却熔断）
			autoupdate.Start(ctx)
			s := g.Server()
			if listenAddr := strings.TrimSpace(os.Getenv("FNDECK_LISTEN_ADDR")); listenAddr != "" {
				s.SetAddr(listenAddr)
				g.Log().Infof(ctx, "已按 FNDECK_LISTEN_ADDR 覆盖 Hub HTTP 监听地址: %s", listenAddr)
			}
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
			if err = s.Start(); err != nil {
				return err
			}
			sigCtx, stopSig := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
			defer stopSig()
			<-sigCtx.Done()

			drainSec := parseHubShutdownDrainSec()
			autoupdate.SetHubDraining(true)
			if drainSec > 0 {
				g.Log().Infof(ctx, "收到停机信号，Hub 已进入排空状态（/health 返回 503），等待 %d 秒供前置反代摘流与在途请求完成...", drainSec)
				time.Sleep(time.Duration(drainSec) * time.Second)
			}
			if shutErr := s.Shutdown(); shutErr != nil {
				g.Log().Warningf(ctx, "Hub HTTP 服务优雅停机返回异常: %v", shutErr)
			}
			return nil
		},
	}
)
