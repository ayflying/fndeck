// Package app 实现迷你应用全生命周期管理、节点池调度、一键迁移、加密环境变量与版本发布。
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	svcDataPool "github.com/ayflying/fndeck/server/internal/service/datapool"
	"github.com/ayflying/fndeck/server/internal/service/dataproxy"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	svcNode "github.com/ayflying/fndeck/server/internal/service/node"
	"github.com/ayflying/fndeck/server/internal/service/pgschema"
	"github.com/ayflying/fndeck/server/internal/service/policy"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
	svcWorkspace "github.com/ayflying/fndeck/server/internal/service/workspace"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// Service 提供应用管理与发版编排能力。
type Service struct {
	wsSvc       *svcWorkspace.Service
	nodeSvc     *svcNode.Service
	dataPoolSvc *svcDataPool.Service
	artifactSvc *artifact.Service
	pgSchemaSvc *pgschema.Service
	hub         *tunnel.Hub
}

// New 创建应用服务实例。
func New() *Service {
	return &Service{
		wsSvc:       svcWorkspace.New(),
		nodeSvc:     svcNode.New(),
		dataPoolSvc: svcDataPool.New(),
		artifactSvc: artifact.New(),
		pgSchemaSvc: pgschema.New(),
		hub:         tunnel.DefaultHub(),
	}
}

// BuildAppURL 构造应用的标准单级泛域名访问地址（如 https://ceshi-ayflying.fn.yunloli.cn）。
// 实时读取系统管理的默认泛域名后缀与 HTTPS 开关，适配单张 *.base_domain 泛域名通配符证书。
func BuildAppURL(wsSlug, appSlug string) string {
	return fmt.Sprintf("%s://%s-%s.%s", sysconfig.PublicScheme(), appSlug, wsSlug, sysconfig.DefaultDomain())
}

var appSlugRegexp = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*[a-z0-9]$`)

// validateCreatePlanForPAT 校验通过 PAT / MCP 创建应用时的免费版安全红线：
// 仅允许绑定零月费免费套餐，且禁止开启超额自动转按量计费，避免 AI 误操作触发意外扣费。
func validateCreatePlanForPAT(selectedPlan *entity.BillingPlans, overagePayg bool) error {
	if overagePayg {
		return gerror.NewCode(gcode.CodeNotAuthorized, "通过 PAT 或 MCP 创建应用仅支持免费套餐且不允许开启超额按量计费，如需开启请在网站管理台操作")
	}
	if !billing.IsFreePlan(selectedPlan) {
		return gerror.NewCode(gcode.CodeNotAuthorized, "通过 PAT 或 MCP 仅支持创建免费套餐应用，如需选择付费套餐请在网站管理台操作")
	}
	return nil
}

// validateCreateBaseParams 统一校验应用创建基础字段（同时覆盖 HTTP REST 与 MCP 内部调用入口）。
func validateCreateBaseParams(slug, mode, runtime, authMode string) error {
	if len(slug) < 2 || len(slug) > 32 || !appSlugRegexp.MatchString(slug) {
		return gerror.NewCode(gcode.CodeValidationFailed, "应用短名 slug 须为 2~32 位小写字母、数字或中划线，且首尾须为字母或数字")
	}
	if mode != consts.AppModeCode && mode != consts.AppModeImage {
		return gerror.NewCode(gcode.CodeValidationFailed, "运行轨道 mode 仅支持 code 或 image")
	}
	if mode == consts.AppModeCode {
		switch runtime {
		case consts.RuntimeNode, consts.RuntimeBun, consts.RuntimePython:
		default:
			return gerror.NewCode(gcode.CodeValidationFailed, "代码热加载轨道必须指定有效 runtime（node、bun 或 python）")
		}
	}
	if authMode != "" && authMode != consts.AppAuthPublic && authMode != consts.AppAuthToken {
		return gerror.NewCode(gcode.CodeValidationFailed, "访问模式 auth_mode 仅支持 public 或 token")
	}
	return nil
}

// Create 创建迷你应用（校验 RBAC、节点池可见性、镜像权限红线，并按需自动分配独立 PG Schema）。
func (s *Service) Create(ctx context.Context, req *v1.CreateReq) (*v1.CreateRes, error) {
	ws, _, err := s.wsSvc.RequireWorkspaceRole(ctx, req.Ws, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}

	slug := strings.ToLower(strings.TrimSpace(req.Slug))
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	runtime := strings.ToLower(strings.TrimSpace(req.Runtime))
	if mode == consts.AppModeImage {
		runtime = ""
	}
	authMode := strings.ToLower(strings.TrimSpace(req.AuthMode))
	if err = validateCreateBaseParams(slug, mode, runtime, authMode); err != nil {
		return nil, err
	}

	// 前置校验所选套餐有效性及账户可用额度；PAT/MCP 调用仅允许创建免费套餐应用且禁止开启超额按量
	billingSvc := billing.New()
	var selectedPlan *entity.BillingPlans
	if authUser.AuthType == consts.AuthTypePAT {
		if req.OveragePayg {
			return nil, validateCreatePlanForPAT(nil, true)
		}
		if req.PlanId <= 0 {
			selectedPlan, err = billingSvc.FindDefaultFreePlan(ctx, authUser.IsSuperAdmin())
		} else {
			selectedPlan, err = billingSvc.ValidatePlanForNewApp(ctx, ws.OwnerUserId, req.PlanId, authUser.IsSuperAdmin())
		}
		if err != nil {
			return nil, err
		}
		if err = validateCreatePlanForPAT(selectedPlan, req.OveragePayg); err != nil {
			return nil, err
		}
	} else {
		selectedPlan, err = billingSvc.ValidatePlanForNewApp(ctx, ws.OwnerUserId, req.PlanId, authUser.IsSuperAdmin())
		if err != nil {
			return nil, err
		}
	}

	var effPolicy *policy.EffectivePolicy
	if !authUser.IsSuperAdmin() {
		effPolicy, err = policy.ResolveUserPolicy(ctx, authUser.UserId)
		if err != nil {
			return nil, gerror.Wrap(err, "加载用户组配额策略失败")
		}
		// 未加入任何用户组的普通账号禁止创建应用，必须先由管理员分配用户组或在基础配置中指定默认注册用户组
		if !effPolicy.HasGroups {
			return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前账号尚未分配用户组，暂不允许创建应用，请联系管理员为您分配用户组")
		}
		// 仅对免费套餐应用校验用户组最大免费应用数上限；收费套餐应用不限制数量
		if effPolicy.MaxApps > 0 && billing.IsFreePlan(selectedPlan) {
			if err = billingSvc.CheckFreePlanAppQuota(ctx, authUser.UserId, effPolicy.MaxApps, []int64{ws.Id}, 0); err != nil {
				return nil, err
			}
		}
		// 自定义镜像安全红线：需工作空间配额或用户组显式授权
		if mode == consts.AppModeImage && !workspaceAllowsCustomImage(ws.QuotaJson) && !effPolicy.AllowCustomImage {
			return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前账号或工作空间未开通自定义容器镜像权限，请联系管理员")
		}
		// 独立 PostgreSQL 权限校验
		if req.EnablePostgres && !effPolicy.AllowPostgres {
			return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前所属用户组未开通独立 PostgreSQL 数据库权限")
		}
	}

	var pool *entity.NodePools
	poolSlug := strings.TrimSpace(req.PoolSlug)
	if poolSlug == "" {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "必须指定目标节点池 pool_slug")
	}
	err = dao.NodePools.Ctx(ctx).Where(do.NodePools{Slug: poolSlug}).Scan(&pool)
	if err != nil {
		return nil, gerror.Wrap(err, "查询目标节点池失败")
	}
	if pool == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标节点池不存在")
	}
	var allowedPools map[int64]bool
	if effPolicy != nil {
		allowedPools = effPolicy.AllowedPoolIDs
	}
	if !svcNode.CanAccessPoolWithGroup(authUser, pool, ws.Id, allowedPools) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前账号或工作空间无权调度至该节点池")
	}

	dupCount, err := dao.Apps.Ctx(ctx).Where(do.Apps{WorkspaceId: ws.Id, Slug: slug}).Count()
	if err != nil {
		return nil, gerror.Wrap(err, "校验应用名称唯一性失败")
	}
	if dupCount > 0 {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "工作空间内已存在同名应用")
	}
	// 单级横杠域名防撞校验：避免其他空间出现相同的 <app>-<ws> 组合导致跨空间域名冲突
	if conflict, err := hasCrossWorkspaceSubdomainConflict(ctx, ws.Id, ws.Slug, slug); err != nil {
		return nil, gerror.Wrap(err, "校验默认子域名冲突失败")
	} else if conflict {
		return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "默认域名 %s-%s.%s 与其他空间已有应用冲突，请更换应用标识", slug, ws.Slug, sysconfig.DefaultDomain())
	}

	if authMode == "" {
		authMode = consts.AppAuthPublic
	}

	var (
		plainAccessToken string
		accessTokenHash  string
	)
	if authMode == consts.AppAuthToken {
		plainAccessToken, err = crypto.GenerateRandomToken("fna_", 24)
		if err != nil {
			return nil, err
		}
		accessTokenHash = crypto.SHA256Hex(plainAccessToken)
	}

	plainDataToken, err := crypto.GenerateRandomToken("fndat_", 24)
	if err != nil {
		return nil, err
	}
	dataTokenHash := crypto.SHA256Hex(plainDataToken)

	scaleCfg := normalizeScaleConfig(req.ScaleConfig, pool.DriverType)
	if effPolicy != nil {
		if err = validateScaleAgainstPolicy(req.ScaleConfig, &scaleCfg, effPolicy); err != nil {
			return nil, err
		}
	}
	scaleBytes, _ := json.Marshal(scaleCfg)

	var assignedNodeId any
	if selected, selErr := s.nodeSvc.SelectOnlineNode(ctx, pool.Id); selErr == nil && selected != nil {
		assignedNodeId = selected.Id
	}

	// 按优先级（显式指定数据池 -> 计算池默认亲和数据池 -> 平台默认数据池）选择独立 PG / Redis 数据节点
	var selectedPGNode *entity.DataNodes
	if req.EnablePostgres {
		selectedPGNode, err = s.dataPoolSvc.SelectNodeForNewApp(ctx, authUser, ws.Id, consts.DataEnginePG, req.PgPoolSlug, pool.DefaultPgPoolId)
		if err != nil {
			return nil, err
		}
	}
	selectedRedisNode, err := s.dataPoolSvc.SelectNodeForNewApp(ctx, authUser, ws.Id, consts.DataEngineRedis, req.RedisPoolSlug, pool.DefaultRedisPoolId)
	if err != nil {
		return nil, err
	}
	var pgNodeID, redisNodeID int64
	if selectedPGNode != nil {
		pgNodeID = selectedPGNode.Id
	}
	if selectedRedisNode != nil {
		redisNodeID = selectedRedisNode.Id
	}

	appID, err := dao.Apps.Ctx(ctx).Data(do.Apps{
		WorkspaceId:     ws.Id,
		PoolId:          pool.Id,
		AssignedNodeId:  assignedNodeId,
		PgNodeId:        pgNodeID,
		RedisNodeId:     redisNodeID,
		Slug:            slug,
		Mode:            mode,
		Runtime:         runtime,
		AuthMode:        authMode,
		AccessTokenHash: accessTokenHash,
		DataTokenHash:   dataTokenHash,
		EnablePostgres:  req.EnablePostgres,
		ScaleConfigJson: string(scaleBytes),
		RateLimitQps:    20,
		RoutingStrategy: consts.RoutingLeastConn,
		StickyKey:       "",
		Status:          consts.AppStatusCreated,
	}).InsertAndGetId()
	if err != nil {
		return nil, gerror.Wrap(err, "创建应用记录失败")
	}
	if nodeID, ok := assignedNodeId.(int64); ok && nodeID > 0 {
		s.ensurePrimaryDeployment(ctx, &entity.Apps{Id: appID, AssignedNodeId: nodeID}, scaleCfg)
	}

	// 将内置数据令牌明文以加密形式写入 app_envs（键名 FNDECK_DATA_TOKEN），供容器自动注入
	dataTokenCipher, err := crypto.EncryptSecret(plainDataToken)
	if err != nil {
		return nil, err
	}
	_, _ = dao.AppEnvs.Ctx(ctx).Data(do.AppEnvs{
		AppId:          appID,
		EnvKey:         "FNDECK_DATA_TOKEN",
		EnvValueCipher: dataTokenCipher,
		IsSecret:       true,
	}).Insert()

	var pgSchemaName string
	if req.EnablePostgres {
		var prov *pgschema.ProvisionResult
		var provErr error
		if selectedPGNode != nil {
			if writeDSN, _, ok := svcDataPool.ResolvePGNodeDSNs(ctx, selectedPGNode.Id); ok {
				prov, provErr = s.pgSchemaSvc.ProvisionOnDSN(ctx, ws.Id, appID, writeDSN)
			} else {
				provErr = gerror.NewCode(gcode.CodeInternalError, "解密目标 PG 数据节点连接串失败")
			}
		} else {
			prov, provErr = s.pgSchemaSvc.Provision(ctx, ws.Id, appID)
		}
		if provErr != nil {
			// 分配失败时回滚清理刚建的应用记录，避免半残数据
			_, _ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Delete()
			return nil, provErr
		}
		pgSchemaName = prov.SchemaName
		_, err = dao.Apps.Ctx(ctx).
			Where(do.Apps{Id: appID}).
			Data(do.Apps{
				PgSchemaName: prov.SchemaName,
				PgDsnCipher:  prov.DSNCipher,
			}).Update()
		if err != nil {
			return nil, gerror.Wrap(err, "保存应用独立 PG Schema 信息失败")
		}
	}

	// 绑定应用初始包月套餐并完成扣款（失败则彻底回滚刚建的应用与 PG 资源，确保不存在无套餐应用）
	activePlan, err := billingSvc.BindInitialAppSubscription(
		ctx,
		appID,
		ws.OwnerUserId,
		authUser.UserId,
		ws.Slug+"/"+slug,
		selectedPlan.Id,
		req.OveragePayg,
		authUser.IsSuperAdmin(),
	)
	if err != nil {
		var rollbackApp *entity.Apps
		if _ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Scan(&rollbackApp); rollbackApp != nil {
			s.purgeAppAllResources(ctx, ws, rollbackApp)
		}
		_, _ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Delete()
		return nil, err
	}

	// 新建应用后立即清理泛域名 404 负缓存（兼容单级 <app>-<ws> 与旧版 <app>.<ws>），并同步数据节点 Agent 快照
	secguard.InvalidateSubdomainCache(ctx, "")
	dataproxy.Default().ScheduleSync()

	var created *entity.Apps
	_ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Scan(&created)
	item := s.toAppItem(created, ws.Slug, pool.Slug, pool.DriverType)
	item.PgSchemaName = pgSchemaName
	item.ActivePlan = activePlan

	audit.Record(ctx, "app.create", "app", ws.Slug+"/"+slug, map[string]any{
		"pool_slug":       pool.Slug,
		"plan_id":         selectedPlan.Id,
		"plan_code":       selectedPlan.Code,
		"overage_payg":    req.OveragePayg,
		"mode":            mode,
		"runtime":         runtime,
		"enable_postgres": req.EnablePostgres,
	})

	return &v1.CreateRes{
		App:         item,
		AccessToken: plainAccessToken,
	}, nil
}

// List 列出工作空间内当前用户有权访问的应用：
// - 工作空间成员/超管返回该空间全部应用；
// - 仅受邀为单应用协作者（app_members）时仅返回其被授权的应用子集；
// - 当 req.Ws == "*" 时跨全部有权访问的工作空间聚合返回（供 MCP 发现新建空间与跨空间协作应用）。
func (s *Service) List(ctx context.Context, req *v1.ListReq) (*v1.ListRes, error) {
	if strings.TrimSpace(req.Ws) == "*" {
		return s.listAllAccessibleApps(ctx)
	}
	ws, _, allowedAppIDs, err := s.wsSvc.ResolveWorkspaceAccess(ctx, req.Ws, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}
	var apps []*entity.Apps
	q := dao.Apps.Ctx(ctx).Where(do.Apps{WorkspaceId: ws.Id})
	if allowedAppIDs != nil {
		if len(allowedAppIDs) == 0 {
			return &v1.ListRes{Items: []v1.AppItem{}}, nil
		}
		q = q.WhereIn(dao.Apps.Columns().Id, allowedAppIDs)
	}
	err = q.OrderDesc(dao.Apps.Columns().Id).Scan(&apps)
	if err != nil {
		return nil, gerror.Wrap(err, "查询应用列表失败")
	}
	return s.buildAppListItems(ctx, apps, map[int64]string{ws.Id: ws.Slug}), nil
}

func (s *Service) listAllAccessibleApps(ctx context.Context) (*v1.ListRes, error) {
	wsList, err := s.wsSvc.List(ctx)
	if err != nil {
		return nil, err
	}
	if len(wsList.Items) == 0 {
		return &v1.ListRes{Items: []v1.AppItem{}}, nil
	}
	var (
		allApps []*entity.Apps
		wsSlugs = make(map[int64]string, len(wsList.Items))
	)
	for _, w := range wsList.Items {
		wsSlugs[w.Id] = w.Slug
		_, _, allowedIDs, accErr := s.wsSvc.ResolveWorkspaceAccess(ctx, w.Slug, consts.ScopeAppsRead)
		if accErr != nil {
			continue
		}
		var sub []*entity.Apps
		q := dao.Apps.Ctx(ctx).Where(do.Apps{WorkspaceId: w.Id})
		if allowedIDs != nil {
			if len(allowedIDs) == 0 {
				continue
			}
			q = q.WhereIn(dao.Apps.Columns().Id, allowedIDs)
		}
		if scanErr := q.OrderDesc(dao.Apps.Columns().Id).Scan(&sub); scanErr == nil {
			allApps = append(allApps, sub...)
		}
	}
	return s.buildAppListItems(ctx, allApps, wsSlugs), nil
}

func (s *Service) buildAppListItems(ctx context.Context, apps []*entity.Apps, wsSlugs map[int64]string) *v1.ListRes {
	poolMap := s.loadPoolMap(ctx)
	appIDs := make([]int64, 0, len(apps))
	for _, a := range apps {
		appIDs = append(appIDs, a.Id)
	}
	planBriefMap := billing.New().BatchGetAppActivePlanBriefs(ctx, appIDs)

	items := make([]v1.AppItem, 0, len(apps))
	for _, a := range apps {
		p := poolMap[a.PoolId]
		pSlug, driverType := "", ""
		if p != nil {
			pSlug, driverType = p.Slug, p.DriverType
		}
		item := s.toAppItem(a, wsSlugs[a.WorkspaceId], pSlug, driverType)
		item.ActivePlan = planBriefMap[a.Id]
		items = append(items, item)
	}
	return &v1.ListRes{Items: items}
}

// Detail 查看应用详情、版本历史与环境变量键名列表（不回显密文）。
func (s *Service) Detail(ctx context.Context, req *v1.DetailReq) (*v1.DetailRes, error) {
	ws, appRec, pool, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}
	return s.buildDetailRes(ctx, ws, appRec, pool)
}

// DetailById 按应用唯一 ID 查看应用详情，统一复用应用级与工作空间级 RBAC 及 PAT 隔离校验。
func (s *Service) DetailById(ctx context.Context, req *v1.DetailByIdReq) (*v1.DetailByIdRes, error) {
	ws, appRec, _, err := s.wsSvc.RequireAppRoleByID(ctx, req.Id, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}
	var pool *entity.NodePools
	if err := dao.NodePools.Ctx(ctx).Where(do.NodePools{Id: appRec.PoolId}).Scan(&pool); err != nil {
		return nil, gerror.Wrap(err, "查询应用所属节点池失败")
	}
	if pool == nil {
		pool = &entity.NodePools{}
	}
	det, err := s.buildDetailRes(ctx, ws, appRec, pool)
	if err != nil {
		return nil, err
	}
	return &v1.DetailByIdRes{
		App:        det.App,
		Releases:   det.Releases,
		EnvKeys:    det.EnvKeys,
		EnvVars:    det.EnvVars,
		SystemEnvs: det.SystemEnvs,
	}, nil
}

// buildDetailRes 统一组装应用详情、最近版本、自定义环境变量及单行系统自动注入变量明细，供按 slug 与按 ID 查询共用。
func (s *Service) buildDetailRes(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps, pool *entity.NodePools) (*v1.DetailRes, error) {
	var releases []*entity.AppReleases
	_ = dao.AppReleases.Ctx(ctx).
		Where(do.AppReleases{AppId: appRec.Id}).
		OrderDesc(dao.AppReleases.Columns().VersionNo).
		Limit(20).
		Scan(&releases)

	relItems := make([]v1.ReleaseItem, 0, len(releases))
	for _, r := range releases {
		relItems = append(relItems, toReleaseItem(r))
	}

	canViewCustomEnvVals := false
	if _, _, _, devErr := s.wsSvc.RequireAppRoleByID(ctx, appRec.Id, consts.WorkspaceRoleDev, consts.ScopeAppsRead); devErr == nil {
		canViewCustomEnvVals = true
	}
	envKeys, envVars, err := s.listEnvItems(ctx, appRec.Id, canViewCustomEnvVals)
	if err != nil {
		return nil, err
	}
	appItem := s.toAppItem(appRec, ws.Slug, pool.Slug, pool.DriverType)
	appItem.Deployments = s.loadAppDeploymentItems(ctx, appRec.Id)
	appItem.ActivePlan = billing.New().GetAppActivePlanBrief(ctx, appRec.Id)
	sysEnvs := s.buildSystemEnvItems(ctx, ws, appRec, releases)
	return &v1.DetailRes{
		App:        appItem,
		Releases:   relItems,
		EnvKeys:    envKeys,
		EnvVars:    envVars,
		SystemEnvs: sysEnvs,
	}, nil
}

// UsageOverview 返回指定应用当前自然月与今日的四栏资源概况（云函数、云数据库、内置云存储、前端网页托管）。
func (s *Service) UsageOverview(ctx context.Context, req *v1.UsageOverviewReq) (*v1.UsageOverviewRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}
	overview, err := billing.New().GetAppUsageOverview(ctx, appRec, ws.OwnerUserId)
	if err != nil {
		return nil, err
	}
	return &v1.UsageOverviewRes{Overview: *overview}, nil
}

// Update 更新应用扩缩容、访问控制与补开独立 PG Schema 配置（跨节点池迁移统一由 StartMigration 独立异步执行）。
func (s *Service) Update(ctx context.Context, req *v1.UpdateReq) (*v1.UpdateRes, error) {
	ws, appRec, pool, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}

	// 跨节点池切换涉及全量数据搬迁、自动重试与失败回退，禁止通过配置保存接口直接修改，统一引导至专用迁移入口
	if targetSlug := strings.TrimSpace(req.PoolSlug); targetSlug != "" && targetSlug != pool.Slug {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "跨节点池迁移请使用右上角「迁移节点池」按钮或 POST /migrate 专用接口")
	}

	var (
		updateData       = do.Apps{}
		hasUpdateFields  bool
		newPool          = pool
		plainAccessToken string
		pgEnabledNow     bool
	)

	var effPolicy *policy.EffectivePolicy
	if !authUser.IsSuperAdmin() {
		effPolicy, err = policy.ResolveUserPolicy(ctx, authUser.UserId)
		if err != nil {
			return nil, gerror.Wrap(err, "加载用户组配额策略失败")
		}
	}

	if req.EnablePostgres != nil && *req.EnablePostgres && !appRec.EnablePostgres {
		if effPolicy != nil && !effPolicy.AllowPostgres {
			return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前所属用户组未开通独立 PostgreSQL 数据库权限")
		}
		if _, err = s.EnsurePostgres(ctx, ws.Id, appRec); err != nil {
			return nil, err
		}
		pgEnabledNow = true
	}

	if req.AuthMode != "" && req.AuthMode != appRec.AuthMode {
		updateData.AuthMode = req.AuthMode
		hasUpdateFields = true
		if req.AuthMode == consts.AppAuthToken {
			plainAccessToken, err = crypto.GenerateRandomToken("fna_", 24)
			if err != nil {
				return nil, err
			}
			updateData.AccessTokenHash = crypto.SHA256Hex(plainAccessToken)
		} else {
			updateData.AccessTokenHash = ""
		}
	}

	if req.RateLimitQps != nil && *req.RateLimitQps > 0 {
		updateData.RateLimitQps = *req.RateLimitQps
		hasUpdateFields = true
	}

	if strategy := strings.TrimSpace(req.RoutingStrategy); strategy != "" && strategy != appRec.RoutingStrategy {
		updateData.RoutingStrategy = strategy
		hasUpdateFields = true
	}
	if req.StickyKey != nil {
		sk := strings.TrimSpace(*req.StickyKey)
		if sk != appRec.StickyKey {
			updateData.StickyKey = sk
			hasUpdateFields = true
		}
	}

	scaleChanged := false
	if req.ScaleConfig != nil {
		curScale := normalizeScaleConfig(req.ScaleConfig, newPool.DriverType)
		if effPolicy != nil {
			if err = validateScaleAgainstPolicy(req.ScaleConfig, &curScale, effPolicy); err != nil {
				return nil, err
			}
		}
		b, _ := json.Marshal(curScale)
		updateData.ScaleConfigJson = string(b)
		hasUpdateFields = true
		scaleChanged = true
	}

	if hasUpdateFields {
		_, err = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appRec.Id}).Data(updateData).Update()
		if err != nil {
			return nil, gerror.Wrap(err, "更新应用配置失败")
		}
	}

	var refreshed *entity.Apps
	_ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appRec.Id}).Scan(&refreshed)

	// 若刚补开独立 PG 或修改了扩缩容配置且已有生效版本，重新下发多节点以立即生效新副本数与环境变量
	if (pgEnabledNow || scaleChanged) && refreshed.ActiveReleaseId > 0 {
		var rel *entity.AppReleases
		_ = dao.AppReleases.Ctx(ctx).Where(do.AppReleases{Id: refreshed.ActiveReleaseId}).Scan(&rel)
		if rel != nil {
			_, _ = s.dispatchReleaseToDeployments(ctx, ws, refreshed, rel, nil)
		}
	}
	if hasUpdateFields {
		tunnel.DefaultGatewayHub().ScheduleSnapshotBroadcast()
	}

	audit.Record(ctx, "app.update", "app", ws.Slug+"/"+refreshed.Slug, map[string]any{
		"pool_slug":        newPool.Slug,
		"pg_enabled_now":   pgEnabledNow,
		"auth_mode":        refreshed.AuthMode,
		"rate_limit_qps":   refreshed.RateLimitQps,
		"routing_strategy": refreshed.RoutingStrategy,
		"sticky_key":       refreshed.StickyKey,
	})

	updatedItem := s.toAppItem(refreshed, ws.Slug, newPool.Slug, newPool.DriverType)
	updatedItem.Deployments = s.loadAppDeploymentItems(ctx, refreshed.Id)
	updatedItem.ActivePlan = billing.New().GetAppActivePlanBrief(ctx, refreshed.Id)
	return &v1.UpdateRes{
		App:         updatedItem,
		AccessToken: plainAccessToken,
	}, nil
}

// Delete 彻底销毁应用（仅 workspace_owner 或 super_admin 可操作），默认自动清理容器、KV、
// 独立 PostgreSQL Schema/角色、云存储、静态托管、环境变量、域名证书、定时任务与残留锁/缓存。
func (s *Service) Delete(ctx context.Context, req *v1.DeleteReq) (*v1.DeleteRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleOwner, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}

	// 并发清理应用分布在全部算力节点上的多实例容器，防止跨机残留僵尸进程
	s.deleteAppFromAllDeployments(ctx, ws, appRec)

	// 无论调用方是否传参，销毁应用一律彻底清理关联数据与残留锁/缓存，避免产生孤儿垃圾
	s.purgeAppAllResources(ctx, ws, appRec)

	_, err = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appRec.Id}).Delete()
	if err != nil {
		return nil, gerror.Wrap(err, "删除应用失败")
	}
	// 立即驱逐全集群 Hub 的 FNDECK_DATA_TOKEN 内存缓存，防止已删应用令牌在 TTL 窗口内继续访问数据面
	appdata.InvalidateDataTokenApp(ctx, appRec.Id)
	audit.Record(ctx, "app.delete", "app", ws.Slug+"/"+appRec.Slug, map[string]any{
		"purged_all": true,
	})
	return &v1.DeleteRes{Deleted: true}, nil
}

// SetEnv 批量写入或删除应用加密环境变量（AES-256-GCM 密文存储，永不回显明文）。
// 若应用已有活跃版本且未显式传入 apply=false，则自动调用 dispatchReleaseToDeployments 触发零停机滚动生效（休眠应用仅刷新冷备壳不唤醒）。
func (s *Service) SetEnv(ctx context.Context, req *v1.SetEnvReq) (*v1.SetEnvRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeEnvWrite)
	if err != nil {
		return nil, err
	}

	for rawKey, valPtr := range req.Vars {
		key := strings.TrimSpace(rawKey)
		if err := ValidateUserEnvKey(key); err != nil {
			return nil, err
		}
		if valPtr == nil {
			_, _ = dao.AppEnvs.Ctx(ctx).Where(do.AppEnvs{AppId: appRec.Id, EnvKey: key}).Delete()
			continue
		}
		cipherVal, encErr := crypto.EncryptSecret(*valPtr)
		if encErr != nil {
			return nil, encErr
		}
		var existing *entity.AppEnvs
		_ = dao.AppEnvs.Ctx(ctx).Where(do.AppEnvs{AppId: appRec.Id, EnvKey: key}).Scan(&existing)
		if existing == nil {
			_, err = dao.AppEnvs.Ctx(ctx).Data(do.AppEnvs{
				AppId:          appRec.Id,
				EnvKey:         key,
				EnvValueCipher: cipherVal,
				IsSecret:       true,
			}).Insert()
		} else {
			_, err = dao.AppEnvs.Ctx(ctx).
				Where(do.AppEnvs{Id: existing.Id}).
				Data(do.AppEnvs{EnvValueCipher: cipherVal, IsSecret: true}).
				Update()
		}
		if err != nil {
			return nil, gerror.Wrap(err, "保存加密环境变量失败")
		}
	}

	keys, err := s.listEnvKeys(ctx, appRec.Id)
	if err != nil {
		return nil, err
	}

	shouldApply := req.Apply == nil || *req.Apply
	applied := false
	applyMessage := ""
	switch {
	case !shouldApply:
		applyMessage = "环境变量已保存（已跳过实时生效，下次发版或重启生效）"
	case appRec.ActiveReleaseId <= 0:
		applyMessage = "环境变量已保存，将在首次发版时自动注入容器"
	case migrationguard.IsAppMigratingStatus(appRec.Status):
		applyMessage = "环境变量已保存，应用正在数据迁移中，将在迁移完成后自动生效"
	default:
		var rel *entity.AppReleases
		_ = dao.AppReleases.Ctx(ctx).Where(do.AppReleases{Id: appRec.ActiveReleaseId}).Scan(&rel)
		if rel == nil {
			applyMessage = "环境变量已保存，将在下次发版时生效"
		} else if _, dErr := s.dispatchReleaseToDeployments(ctx, ws, appRec, rel, nil); dErr != nil {
			g.Log().Warningf(ctx, "应用 %s/%s 更新环境变量后自动滚动生效未完成: %v", ws.Slug, appRec.Slug, dErr)
			applyMessage = fmt.Sprintf("环境变量已保存，但实时滚动下发未完成（%v），将在节点恢复或下次发版时自动生效", dErr)
		} else {
			applied = true
			applyMessage = "环境变量已保存并零停机滚动生效"
		}
	}

	changedKeys := make([]string, 0, len(req.Vars))
	for k := range req.Vars {
		changedKeys = append(changedKeys, strings.TrimSpace(k))
	}
	audit.Record(ctx, "app.env.update", "app", req.Ws+"/"+appRec.Slug, map[string]any{
		"changed_keys": changedKeys,
		"applied":      applied,
	})
	return &v1.SetEnvRes{
		EnvKeys:      keys,
		Applied:      applied,
		ApplyMessage: applyMessage,
	}, nil
}

// EnsurePostgres 为尚未开启独立 PG Schema 的应用幂等补开并回写 apps 记录（供 PATCH 与 MCP 共用）。
func (s *Service) EnsurePostgres(ctx context.Context, workspaceID int64, appRec *entity.Apps) (*entity.Apps, error) {
	if appRec == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "应用不存在")
	}
	if appRec.EnablePostgres && strings.TrimSpace(appRec.PgSchemaName) != "" {
		return appRec, nil
	}
	var (
		prov     *pgschema.ProvisionResult
		err      error
		pgNodeID = appRec.PgNodeId
	)
	if pgNodeID <= 0 {
		var preferredPGPoolID int64
		var pool *entity.NodePools
		if _ = dao.NodePools.Ctx(ctx).Where(do.NodePools{Id: appRec.PoolId}).Scan(&pool); pool != nil {
			preferredPGPoolID = pool.DefaultPgPoolId
		}
		authUser, _ := bizctx.MustAuthUser(ctx)
		if picked, pickErr := s.dataPoolSvc.SelectNodeForNewApp(ctx, authUser, workspaceID, consts.DataEnginePG, "", preferredPGPoolID); pickErr == nil && picked != nil {
			pgNodeID = picked.Id
		}
	}
	if pgNodeID > 0 {
		if writeDSN, _, ok := svcDataPool.ResolvePGNodeDSNs(ctx, pgNodeID); ok {
			prov, err = s.pgSchemaSvc.ProvisionOnDSN(ctx, workspaceID, appRec.Id, writeDSN)
		} else {
			err = gerror.NewCode(gcode.CodeInternalError, "解密目标 PG 数据节点连接串失败")
		}
	} else {
		prov, err = s.pgSchemaSvc.Provision(ctx, workspaceID, appRec.Id)
	}
	if err != nil {
		return nil, err
	}
	_, err = dao.Apps.Ctx(ctx).
		Where(do.Apps{Id: appRec.Id}).
		Data(do.Apps{
			EnablePostgres: true,
			PgNodeId:       pgNodeID,
			PgSchemaName:   prov.SchemaName,
			PgDsnCipher:    prov.DSNCipher,
		}).Update()
	if err != nil {
		return nil, gerror.Wrap(err, "保存应用独立 PG Schema 信息失败")
	}
	appRec.EnablePostgres = true
	appRec.PgNodeId = pgNodeID
	appRec.PgSchemaName = prov.SchemaName
	appRec.PgDsnCipher = prov.DSNCipher
	appdata.InvalidateAppSQLCache(appRec.Id)
	dataproxy.Default().ScheduleSync()
	return appRec, nil
}

// ResolveAppForInternal 供 MCP、网关等内部模块复用权限校验并解析应用实体。
func (s *Service) ResolveAppForInternal(ctx context.Context, wsSlug, appSlug, minRole, scope string) (*entity.Workspaces, *entity.Apps, *entity.NodePools, error) {
	return s.resolveApp(ctx, wsSlug, appSlug, minRole, scope)
}

func (s *Service) resolveApp(ctx context.Context, wsSlug, appSlug, minRole, scope string) (*entity.Workspaces, *entity.Apps, *entity.NodePools, error) {
	ws, appRec, _, err := s.wsSvc.RequireAppRole(ctx, wsSlug, appSlug, minRole, scope)
	if err != nil {
		return nil, nil, nil, err
	}
	// 跨节点池迁移锁定保护：迁移期间放行只读查询（Viewer），统一拦截所有控制面写操作（Developer/Owner）
	if migrationguard.IsAppMigratingStatus(appRec.Status) && consts.WorkspaceRoleRank(minRole) >= consts.WorkspaceRoleRank(consts.WorkspaceRoleDev) {
		return nil, nil, nil, migrationguard.ErrAppMigrating()
	}
	var pool *entity.NodePools
	_ = dao.NodePools.Ctx(ctx).Where(do.NodePools{Id: appRec.PoolId}).Scan(&pool)
	if pool == nil {
		pool = &entity.NodePools{}
	}
	return ws, appRec, pool, nil
}

func (s *Service) listEnvKeys(ctx context.Context, appID int64) ([]string, error) {
	keys, _, err := s.listEnvItems(ctx, appID, false)
	return keys, err
}

func (s *Service) listEnvItems(ctx context.Context, appID int64, includeValues bool) ([]string, []v1.EnvVarItem, error) {
	var envs []*entity.AppEnvs
	err := dao.AppEnvs.Ctx(ctx).
		Where(do.AppEnvs{AppId: appID}).
		OrderAsc(dao.AppEnvs.Columns().EnvKey).
		Scan(&envs)
	if err != nil {
		return nil, nil, gerror.Wrap(err, "查询环境变量列表失败")
	}
	keys := make([]string, 0, len(envs))
	items := make([]v1.EnvVarItem, 0, len(envs))
	for _, e := range envs {
		if e.EnvKey == "FNDECK_DATA_TOKEN" || IsReservedRuntimeEnvKey(e.EnvKey) {
			continue
		}
		keys = append(keys, e.EnvKey)
		if includeValues {
			val := ""
			if plain, decErr := crypto.DecryptSecret(e.EnvValueCipher); decErr == nil {
				val = plain
			}
			items = append(items, v1.EnvVarItem{
				Key:   e.EnvKey,
				Value: val,
			})
		}
	}
	return keys, items, nil
}

// buildSystemEnvItems 构造应用当前生效的平台自动注入变量明细（一行一项，凭据/密码已脱敏），
// 供前端环境变量页直观展示真实代理主机/端口/用户名，并方便复制 ${VAR} 用于自定义别名与拼接。
func (s *Service) buildSystemEnvItems(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps, releases []*entity.AppReleases) []v1.SystemEnvItem {
	ep := dataproxy.Default().ResolveAppDataEndpoints(ctx, appRec)
	dataBaseURL := artifactDownloadBaseURL()
	if ep.HTTPBaseURL != "" {
		dataBaseURL = ep.HTTPBaseURL
	}
	containerPort := 8080
	for _, r := range releases {
		if r.Id == appRec.ActiveReleaseId && r.ContainerPort > 0 {
			containerPort = r.ContainerPort
			break
		}
	}
	if len(releases) > 0 && containerPort == 8080 && releases[0].ContainerPort > 0 {
		containerPort = releases[0].ContainerPort
	}

	relIDPreview := fmt.Sprintf("%d", appRec.ActiveReleaseId)
	if appRec.ActiveReleaseId <= 0 {
		relIDPreview = "发版时生成"
	}

	items := []v1.SystemEnvItem{
		{Key: "PORT", Active: true, StatusLabel: "始终注入", Value: fmt.Sprintf("%d", containerPort), Description: "容器内部监听端口，服务需监听该端口接收流量"},
		{Key: "FNDECK_DATA_URL", Active: true, StatusLabel: "始终注入", Value: dataBaseURL + "/data/v1", Description: "【方式一：HTTP 代理】内置数据 API 基地址（就近 Agent :18081 或 Hub），免驱动访问 SQL/KV/云存储"},
		{Key: "FNDECK_DATA_TOKEN", Active: true, StatusLabel: "始终注入", Value: "••••••••（可用 ${FNDECK_DATA_TOKEN} 引用）", Description: "当前应用专属数据访问令牌，用于 HTTP Bearer 鉴权及 PG/Redis 代理密码"},
	}

	// 仅在应用开启独立 PostgreSQL 时展示 PG 原生代理环境变量，避免未开通时刷屏干扰
	if appRec.EnablePostgres {
		pgActive := ep.PGHost != "" && ep.PGPort > 0
		pgUser := pgschema.RoleNameForApp(ws.Id, appRec.Id)
		pgDB := strings.TrimSpace(appRec.PgSchemaName)
		if pgDB == "" {
			pgDB = pgUser
		}
		pgStatusLabel := "PG 代理暂离线"
		pgURLPreview := "—"
		pgHostPreview, pgPortPreview, pgUserPreview, pgPassPreview, pgDBPreview := "—", "—", "—", "—", "—"
		if pgActive {
			pgStatusLabel = "已生效注入"
			pgHostPreview = ep.PGHost
			pgPortPreview = fmt.Sprintf("%d", ep.PGPort)
			pgUserPreview = pgUser
			pgPassPreview = "••••••••（可用 ${FNDECK_PG_PASS} 引用）"
			pgDBPreview = pgDB
			pgURLPreview = fmt.Sprintf("postgres://%s:••••••@%s:%d/%s?sslmode=disable", pgUser, ep.PGHost, ep.PGPort, pgDB)
		}
		items = append(items,
			v1.SystemEnvItem{Key: "DATABASE_URL", Active: pgActive, StatusLabel: pgStatusLabel, Value: pgURLPreview, Description: "【方式二：PG 原生代理】标准 PostgreSQL 连接串，指向数据节点 Agent 协议代理端口"},
			v1.SystemEnvItem{Key: "FNDECK_PG_HOST", Active: pgActive, StatusLabel: pgStatusLabel, Value: pgHostPreview, Description: "【方式二：PG 拆散】PG 协议代理主机地址"},
			v1.SystemEnvItem{Key: "FNDECK_PG_PORT", Active: pgActive, StatusLabel: pgStatusLabel, Value: pgPortPreview, Description: "【方式二：PG 拆散】PG 协议代理端口（默认 15432）"},
			v1.SystemEnvItem{Key: "FNDECK_PG_USER", Active: pgActive, StatusLabel: pgStatusLabel, Value: pgUserPreview, Description: "【方式二：PG 拆散】应用专属低权限 PG 代理用户名"},
			v1.SystemEnvItem{Key: "FNDECK_PG_PASS", Active: pgActive, StatusLabel: pgStatusLabel, Value: pgPassPreview, Description: "【方式二：PG 拆散】PG 代理认证密码（复用 FNDECK_DATA_TOKEN，非底层真密码）"},
			v1.SystemEnvItem{Key: "FNDECK_PG_DATABASE", Active: pgActive, StatusLabel: pgStatusLabel, Value: pgDBPreview, Description: "【方式二：PG 拆散】应用专属逻辑库/Schema 名称"},
			v1.SystemEnvItem{Key: "FNDECK_PG_SCHEMA", Active: pgActive, StatusLabel: pgStatusLabel, Value: pgDBPreview, Description: "【方式二：PG 拆散】应用专属 PostgreSQL Schema 名称"},
		)
	}

	// 仅在解析到在线 Redis 原生代理或应用显式绑定了 Redis 数据节点时展示 REDIS_URL / FNDECK_REDIS_*；
	// 未绑定托管 Redis 数据池的应用直接隐藏，避免出现“无在线托管 Redis 代理”干扰（KV 仍可通过 FNDECK_DATA_URL 使用）
	redisActive := ep.RedisHost != "" && ep.RedisPort > 0
	if redisActive || appRec.RedisNodeId > 0 {
		redisStatusLabel := "Redis 代理暂离线"
		redisURLPreview, redisHostPreview, redisPortPreview, redisPassPreview, redisDBPreview := "—", "—", "—", "—", "—"
		if redisActive {
			redisStatusLabel = "已生效注入"
			redisHostPreview = ep.RedisHost
			redisPortPreview = fmt.Sprintf("%d", ep.RedisPort)
			redisPassPreview = "••••••••（可用 ${FNDECK_REDIS_PASS} 引用）"
			redisDBPreview = "0"
			redisURLPreview = fmt.Sprintf("redis://:••••••@%s:%d/0", ep.RedisHost, ep.RedisPort)
		}
		items = append(items,
			v1.SystemEnvItem{Key: "REDIS_URL", Active: redisActive, StatusLabel: redisStatusLabel, Value: redisURLPreview, Description: "【方式二：Redis 原生代理】标准 Redis 连接串，指向数据节点 Agent RESP 协议代理端口（按应用前缀硬隔离）"},
			v1.SystemEnvItem{Key: "FNDECK_REDIS_HOST", Active: redisActive, StatusLabel: redisStatusLabel, Value: redisHostPreview, Description: "【方式二：Redis 拆散】Redis 协议代理主机地址"},
			v1.SystemEnvItem{Key: "FNDECK_REDIS_PORT", Active: redisActive, StatusLabel: redisStatusLabel, Value: redisPortPreview, Description: "【方式二：Redis 拆散】Redis 协议代理端口（默认 16379）"},
			v1.SystemEnvItem{Key: "FNDECK_REDIS_PASS", Active: redisActive, StatusLabel: redisStatusLabel, Value: redisPassPreview, Description: "【方式二：Redis 拆散】Redis 代理认证密码（复用 FNDECK_DATA_TOKEN）"},
			v1.SystemEnvItem{Key: "FNDECK_REDIS_DB", Active: redisActive, StatusLabel: redisStatusLabel, Value: redisDBPreview, Description: "【方式二：Redis 拆散】默认逻辑库编号（支持 SELECT 0~15，均映射到本应用独立前缀）"},
		)
	}

	items = append(items,
		v1.SystemEnvItem{Key: "FNDECK_APP_ID", Active: true, StatusLabel: "始终注入", Value: fmt.Sprintf("%d", appRec.Id), Description: "当前应用唯一数字 ID"},
		v1.SystemEnvItem{Key: "FNDECK_WORKSPACE_ID", Active: true, StatusLabel: "始终注入", Value: fmt.Sprintf("%d", ws.Id), Description: "当前应用所属工作空间 ID"},
		v1.SystemEnvItem{Key: "FNDECK_RELEASE_ID", Active: true, StatusLabel: "始终注入", Value: relIDPreview, Description: "当前运行版本 ID"},
		v1.SystemEnvItem{Key: "FNDECK_NODE_UID", Active: true, StatusLabel: "运行期注入", Value: "容器启动时由节点 Agent 注入", Description: "当前副本所在算力节点唯一标识"},
		v1.SystemEnvItem{Key: "FNDECK_INSTANCE_ID", Active: true, StatusLabel: "运行期注入", Value: "容器启动时由节点 Agent 注入", Description: "当前副本实例标识（Docker 为 r0/r1，K3s 为 Pod 名）"},
	)
	return items
}

func (s *Service) loadPoolMap(ctx context.Context) map[int64]*entity.NodePools {
	var pools []*entity.NodePools
	_ = dao.NodePools.Ctx(ctx).Scan(&pools)
	res := make(map[int64]*entity.NodePools, len(pools))
	for _, p := range pools {
		res[p.Id] = p
	}
	return res
}

func (s *Service) getNodeByID(ctx context.Context, nodeID int64) *entity.Nodes {
	var n *entity.Nodes
	_ = dao.Nodes.Ctx(ctx).Where(do.Nodes{Id: nodeID}).Scan(&n)
	return n
}

func (s *Service) toAppItem(a *entity.Apps, wsSlug, poolSlug, driverType string) v1.AppItem {
	crt := ""
	if a.CreatedAt != nil && !a.CreatedAt.IsZero() {
		crt = a.CreatedAt.Time.Format(time.RFC3339)
	}
	replicas, replicasKnown := s.hub.LookupAppReplicas(a.Id)
	strategy := strings.TrimSpace(a.RoutingStrategy)
	if strategy == "" {
		strategy = consts.RoutingLeastConn
	}
	return v1.AppItem{
		Id:              a.Id,
		WorkspaceSlug:   wsSlug,
		PoolSlug:        poolSlug,
		DriverType:      driverType,
		Slug:            a.Slug,
		Url:             BuildAppURL(wsSlug, a.Slug),
		Mode:            a.Mode,
		Runtime:         a.Runtime,
		AuthMode:        a.AuthMode,
		EnablePostgres:  a.EnablePostgres,
		PgSchemaName:    a.PgSchemaName,
		PgNodeId:        a.PgNodeId,
		RedisNodeId:     a.RedisNodeId,
		ActiveReleaseId: a.ActiveReleaseId,
		Status:          ResolveEffectiveAppStatus(a.Status, a.ActiveReleaseId, replicas, replicasKnown),
		Replicas:        replicas,
		RateLimitQps:    a.RateLimitQps,
		RoutingStrategy: strategy,
		StickyKey:       a.StickyKey,
		ScaleConfig:     parseScaleConfig(a.ScaleConfigJson, driverType),
		CreatedAt:       crt,
	}
}

// ResolveEffectiveAppStatus 结合数据库持久化状态与实时副本观测推导对外展示状态：
// - 迁移中、发布中、异常、尚未发版等控制面状态原样保留；
// - 尚未发布后端代码/镜像（activeReleaseID <= 0）但已发布纯静态托管的站点，统一呈现 static（零容器静态托管）；
// - 已发版应用在冷启动唤醒后（replicas > 0）实时呈现 running，避免卡在发版时写入的 sleeping；
// - 已收到心跳确认缩容为 0（replicas == 0 && replicasKnown）时实时呈现 sleeping。
func ResolveEffectiveAppStatus(dbStatus string, activeReleaseID int64, replicas int, replicasKnown bool) string {
	switch dbStatus {
	case consts.AppStatusMigrating, consts.AppStatusDeploying, consts.AppStatusError, consts.AppStatusCreated:
		return dbStatus
	}
	if activeReleaseID <= 0 {
		if dbStatus == consts.AppStatusRunning || dbStatus == consts.AppStatusStatic {
			return consts.AppStatusStatic
		}
		return dbStatus
	}
	if replicas > 0 {
		return consts.AppStatusRunning
	}
	if replicasKnown && dbStatus == consts.AppStatusRunning {
		return consts.AppStatusSleeping
	}
	return dbStatus
}

func toReleaseItem(r *entity.AppReleases) v1.ReleaseItem {
	crt := ""
	if r.CreatedAt != nil && !r.CreatedAt.IsZero() {
		crt = r.CreatedAt.Time.Format(time.RFC3339)
	}
	var portRoutes []v1.PortRoute
	if parsed := tunnel.ParsePortRoutesJSON(r.PortRoutesJson); len(parsed) > 0 {
		portRoutes = make([]v1.PortRoute, 0, len(parsed))
		for _, item := range parsed {
			portRoutes = append(portRoutes, v1.PortRoute{
				Path: item.Path,
				Port: item.Port,
			})
		}
	}
	return v1.ReleaseItem{
		Id:            r.Id,
		VersionNo:     r.VersionNo,
		Mode:          r.Mode,
		ArtifactSha:   r.ArtifactSha256,
		DepsHash:      r.DepsHash,
		EntryPoint:    r.EntryPoint,
		ImageRef:      r.ImageRef,
		ContainerPort: r.ContainerPort,
		PortRoutes:    portRoutes,
		Status:        r.Status,
		Note:          r.Note,
		CreatedAt:     crt,
	}
}

func workspaceAllowsCustomImage(quotaJSON string) bool {
	var q struct {
		AllowCustomImage bool `json:"allow_custom_image"`
	}
	_ = json.Unmarshal([]byte(quotaJSON), &q)
	return q.AllowCustomImage
}

// normalizeScaleConfig 强制应用单容器默认安全护栏，防止 AI 误配导致宿主机资源耗尽。
// 纯 Docker 驱动与 K3s-Knative 驱动统一支持多实例自动扩缩容（1~20 副本）。
func normalizeScaleConfig(in *v1.ScaleConfig, _ string) v1.ScaleConfig {
	cfg := v1.ScaleConfig{
		MinScale:      0,
		MaxScale:      5,
		Concurrency:   20,
		IdleTimeout:   600,
		DrainGraceSec: 30,
		CPUCores:      0.5,
		MemoryMB:      256,
		TimeoutSec:    30,
	}
	if in != nil {
		if in.MinScale >= 0 && in.MinScale <= 20 {
			cfg.MinScale = in.MinScale
		}
		if in.MaxScale >= 1 && in.MaxScale <= 20 {
			cfg.MaxScale = in.MaxScale
		}
		// 高并发 WebSocket / 联机房间单实例可承载万级轻量长连接，上限放开至 50000
		if in.Concurrency >= 1 && in.Concurrency <= 50000 {
			cfg.Concurrency = in.Concurrency
		}
		if in.IdleTimeout >= 30 && in.IdleTimeout <= 86400 {
			cfg.IdleTimeout = in.IdleTimeout
		}
		if in.DrainGraceSec >= 5 && in.DrainGraceSec <= 300 {
			cfg.DrainGraceSec = in.DrainGraceSec
		}
		if in.CPUCores > 0 && in.CPUCores <= 8 {
			cfg.CPUCores = in.CPUCores
		}
		if in.MemoryMB >= 64 && in.MemoryMB <= 8192 {
			cfg.MemoryMB = in.MemoryMB
		}
		if in.TimeoutSec >= 1 && in.TimeoutSec <= 300 {
			cfg.TimeoutSec = in.TimeoutSec
		}
	}
	if cfg.MinScale > cfg.MaxScale {
		cfg.MinScale = cfg.MaxScale
	}
	return cfg
}

func parseScaleConfig(raw, driverType string) v1.ScaleConfig {
	var parsed v1.ScaleConfig
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &parsed)
	}
	return normalizeScaleConfig(&parsed, driverType)
}

// validateScaleAgainstPolicy 按用户组配额校验显式提交的扩缩容与资源上限；未显式填写则自动钳制到配额上限内。
func validateScaleAgainstPolicy(requested *v1.ScaleConfig, normalized *v1.ScaleConfig, p *policy.EffectivePolicy) error {
	if p == nil || normalized == nil {
		return nil
	}
	if requested != nil {
		if p.MaxReplicas > 0 && requested.MaxScale > p.MaxReplicas {
			return gerror.NewCodef(gcode.CodeNotAuthorized, "请求最大副本数（%d）超过所属用户组配额上限（%d）", requested.MaxScale, p.MaxReplicas)
		}
		if p.MaxCPUCores > 0 && requested.CPUCores > p.MaxCPUCores {
			return gerror.NewCodef(gcode.CodeNotAuthorized, "请求 CPU 核数（%.2f）超过所属用户组配额上限（%.2f）", requested.CPUCores, p.MaxCPUCores)
		}
		if p.MaxMemoryMB > 0 && requested.MemoryMB > p.MaxMemoryMB {
			return gerror.NewCodef(gcode.CodeNotAuthorized, "请求内存上限（%d MB）超过所属用户组配额上限（%d MB）", requested.MemoryMB, p.MaxMemoryMB)
		}
	}
	if p.MaxReplicas > 0 && normalized.MaxScale > p.MaxReplicas {
		normalized.MaxScale = p.MaxReplicas
		if normalized.MinScale > normalized.MaxScale {
			normalized.MinScale = normalized.MaxScale
		}
	}
	if p.MaxCPUCores > 0 && normalized.CPUCores > p.MaxCPUCores {
		normalized.CPUCores = p.MaxCPUCores
	}
	if p.MaxMemoryMB > 0 && normalized.MemoryMB > p.MaxMemoryMB {
		normalized.MemoryMB = p.MaxMemoryMB
	}
	return nil
}
