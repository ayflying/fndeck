// Package app 实现迷你应用全生命周期管理、节点池调度、一键迁移、加密环境变量与版本发布。
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
	"github.com/ayflying/fndeck/server/internal/service/appstorage"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	svcDataPool "github.com/ayflying/fndeck/server/internal/service/datapool"
	svcNode "github.com/ayflying/fndeck/server/internal/service/node"
	"github.com/ayflying/fndeck/server/internal/service/pgschema"
	"github.com/ayflying/fndeck/server/internal/service/policy"
	"github.com/ayflying/fndeck/server/internal/service/staticsite"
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

	if req.Mode == consts.AppModeCode && req.Runtime == "" {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "代码热加载轨道必须指定 runtime（node 或 python）")
	}

	var effPolicy *policy.EffectivePolicy
	if !authUser.IsSuperAdmin() {
		effPolicy, err = policy.ResolveUserPolicy(ctx, authUser.UserId)
		if err != nil {
			return nil, gerror.Wrap(err, "加载用户组配额策略失败")
		}
		// 校验空间应用数量上限
		if effPolicy.MaxApps > 0 {
			existingApps, cntErr := dao.Apps.Ctx(ctx).Where(do.Apps{WorkspaceId: ws.Id}).Count()
			if cntErr != nil {
				return nil, gerror.Wrap(cntErr, "统计工作空间应用数失败")
			}
			if existingApps >= effPolicy.MaxApps {
				return nil, gerror.NewCodef(gcode.CodeNotAuthorized, "当前工作空间应用数已达所属用户组上限（%d 个）", effPolicy.MaxApps)
			}
		}
		// 自定义镜像安全红线：需工作空间配额或用户组显式授权
		if req.Mode == consts.AppModeImage && !workspaceAllowsCustomImage(ws.QuotaJson) && !effPolicy.AllowCustomImage {
			return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前账号或工作空间未开通自定义容器镜像权限，请联系管理员")
		}
		// 独立 PostgreSQL 权限校验
		if req.EnablePostgres && !effPolicy.AllowPostgres {
			return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前所属用户组未开通独立 PostgreSQL 数据库权限")
		}
	}

	var pool *entity.NodePools
	poolSlug := strings.TrimSpace(req.PoolSlug)
	if poolSlug != "" {
		err = dao.NodePools.Ctx(ctx).Where(do.NodePools{Slug: poolSlug}).Scan(&pool)
		if err != nil {
			return nil, gerror.Wrap(err, "查询目标节点池失败")
		}
		if pool == nil {
			return nil, gerror.NewCode(gcode.CodeNotFound, "目标节点池不存在")
		}
	} else if req.Mode == consts.AppModeStatic {
		// 纯静态应用无需计算节点，自动匹配首个可用节点池作为逻辑归属
		var allPools []*entity.NodePools
		_ = dao.NodePools.Ctx(ctx).OrderAsc(dao.NodePools.Columns().Id).Scan(&allPools)
		var allowedPools map[int64]bool
		if effPolicy != nil {
			allowedPools = effPolicy.AllowedPoolIDs
		}
		for _, candidate := range allPools {
			if svcNode.CanAccessPoolWithGroup(authUser, candidate, ws.Id, allowedPools) {
				pool = candidate
				break
			}
		}
		if pool == nil {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "系统尚未初始化任何可用节点池，请先创建至少一个节点池")
		}
	} else {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "必须指定目标节点池 pool_slug")
	}
	var allowedPools map[int64]bool
	if effPolicy != nil {
		allowedPools = effPolicy.AllowedPoolIDs
	}
	if !svcNode.CanAccessPoolWithGroup(authUser, pool, ws.Id, allowedPools) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前账号或工作空间无权调度至该节点池")
	}

	slug := strings.ToLower(strings.TrimSpace(req.Slug))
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

	authMode := req.AuthMode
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
	if req.Mode != consts.AppModeStatic {
		if selected, selErr := s.nodeSvc.SelectOnlineNode(ctx, pool.Id); selErr == nil && selected != nil {
			assignedNodeId = selected.Id
		}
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
		Mode:            req.Mode,
		Runtime:         req.Runtime,
		AuthMode:        authMode,
		AccessTokenHash: accessTokenHash,
		DataTokenHash:   dataTokenHash,
		EnablePostgres:  req.EnablePostgres,
		ScaleConfigJson: string(scaleBytes),
		RateLimitQps:    20,
		Status:          consts.AppStatusCreated,
	}).InsertAndGetId()
	if err != nil {
		return nil, gerror.Wrap(err, "创建应用记录失败")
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

	var created *entity.Apps
	_ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Scan(&created)
	item := s.toAppItem(created, ws.Slug, pool.Slug, pool.DriverType)
	item.PgSchemaName = pgSchemaName

	audit.Record(ctx, "app.create", "app", ws.Slug+"/"+slug, map[string]any{
		"pool_slug":       pool.Slug,
		"mode":            req.Mode,
		"runtime":         req.Runtime,
		"enable_postgres": req.EnablePostgres,
	})

	return &v1.CreateRes{
		App:         item,
		AccessToken: plainAccessToken,
	}, nil
}

// List 列出工作空间内全部应用。
func (s *Service) List(ctx context.Context, req *v1.ListReq) (*v1.ListRes, error) {
	ws, _, err := s.wsSvc.RequireWorkspaceRole(ctx, req.Ws, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}
	var apps []*entity.Apps
	err = dao.Apps.Ctx(ctx).
		Where(do.Apps{WorkspaceId: ws.Id}).
		OrderDesc(dao.Apps.Columns().Id).
		Scan(&apps)
	if err != nil {
		return nil, gerror.Wrap(err, "查询应用列表失败")
	}

	poolMap := s.loadPoolMap(ctx)
	items := make([]v1.AppItem, 0, len(apps))
	for _, a := range apps {
		p := poolMap[a.PoolId]
		pSlug, driverType := "", ""
		if p != nil {
			pSlug, driverType = p.Slug, p.DriverType
		}
		items = append(items, s.toAppItem(a, ws.Slug, pSlug, driverType))
	}
	return &v1.ListRes{Items: items}, nil
}

// Detail 查看应用详情、版本历史与环境变量键名列表（不回显密文）。
func (s *Service) Detail(ctx context.Context, req *v1.DetailReq) (*v1.DetailRes, error) {
	ws, appRec, pool, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}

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

	envKeys, err := s.listEnvKeys(ctx, appRec.Id)
	if err != nil {
		return nil, err
	}
	return &v1.DetailRes{
		App:      s.toAppItem(appRec, ws.Slug, pool.Slug, pool.DriverType),
		Releases: relItems,
		EnvKeys:  envKeys,
	}, nil
}

// Update 更新应用配置，并支持通过切换 pool_slug 实现跨节点池（如 Docker 池 → K3s 弹性池）一键迁移。
func (s *Service) Update(ctx context.Context, req *v1.UpdateReq) (*v1.UpdateRes, error) {
	ws, appRec, pool, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}

	var (
		updateData       = do.Apps{}
		hasUpdateFields  bool
		newPool          = pool
		plainAccessToken string
		migrating        bool
		pgEnabledNow     bool
		oldNodeUID       string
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

	if targetSlug := strings.TrimSpace(req.PoolSlug); targetSlug != "" && targetSlug != pool.Slug {
		var targetPool *entity.NodePools
		err = dao.NodePools.Ctx(ctx).Where(do.NodePools{Slug: targetSlug}).Scan(&targetPool)
		if err != nil {
			return nil, gerror.Wrap(err, "查询迁移目标节点池失败")
		}
		if targetPool == nil {
			return nil, gerror.NewCode(gcode.CodeNotFound, "迁移目标节点池不存在")
		}
		var allowedPools map[int64]bool
		if effPolicy != nil {
			allowedPools = effPolicy.AllowedPoolIDs
		}
		if !svcNode.CanAccessPoolWithGroup(authUser, targetPool, ws.Id, allowedPools) {
			return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前账号或工作空间无权迁移至该节点池")
		}
		if appRec.AssignedNodeId > 0 {
			if oldNode := s.getNodeByID(ctx, appRec.AssignedNodeId); oldNode != nil {
				oldNodeUID = oldNode.NodeUid
			}
		}
		newPool = targetPool
		updateData.PoolId = targetPool.Id
		hasUpdateFields = true
		if selected, selErr := s.nodeSvc.SelectOnlineNode(ctx, targetPool.Id); selErr == nil && selected != nil {
			updateData.AssignedNodeId = selected.Id
		}
		migrating = true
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

	if req.ScaleConfig != nil || migrating {
		curScale := parseScaleConfig(appRec.ScaleConfigJson, newPool.DriverType)
		if req.ScaleConfig != nil {
			curScale = normalizeScaleConfig(req.ScaleConfig, newPool.DriverType)
		} else {
			curScale = normalizeScaleConfig(&curScale, newPool.DriverType)
		}
		if effPolicy != nil {
			if err = validateScaleAgainstPolicy(req.ScaleConfig, &curScale, effPolicy); err != nil {
				return nil, err
			}
		}
		b, _ := json.Marshal(curScale)
		updateData.ScaleConfigJson = string(b)
		hasUpdateFields = true
	}

	if hasUpdateFields {
		_, err = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appRec.Id}).Data(updateData).Update()
		if err != nil {
			return nil, gerror.Wrap(err, "更新应用配置失败")
		}
	}

	var refreshed *entity.Apps
	_ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appRec.Id}).Scan(&refreshed)

	// 若发生了节点池迁移或刚补开独立 PG 且已有生效版本，重新下发并通知旧节点清理
	if (migrating || pgEnabledNow) && refreshed.ActiveReleaseId > 0 {
		var rel *entity.AppReleases
		_ = dao.AppReleases.Ctx(ctx).Where(do.AppReleases{Id: refreshed.ActiveReleaseId}).Scan(&rel)
		if rel != nil {
			_, _ = s.dispatchReleaseToNode(ctx, ws, refreshed, rel)
		}
		if migrating && oldNodeUID != "" {
			if s.hub.IsOnline(oldNodeUID) {
				_ = s.hub.CallControl(ctx, oldNodeUID, tunnel.CmdDeleteApp, tunnel.DeleteAppRequest{
					AppID:         refreshed.Id,
					WorkspaceSlug: ws.Slug,
					AppSlug:       refreshed.Slug,
				}, nil)
				s.hub.UnmarkAppHosted(oldNodeUID, refreshed.Id)
			} else {
				recordStaleCleanup(oldNodeUID, staleAppCleanup{
					AppID:         refreshed.Id,
					WorkspaceSlug: ws.Slug,
					AppSlug:       refreshed.Slug,
				})
			}
		}
	}

	audit.Record(ctx, "app.update", "app", ws.Slug+"/"+refreshed.Slug, map[string]any{
		"pool_slug":       newPool.Slug,
		"migrating":       migrating,
		"pg_enabled_now":  pgEnabledNow,
		"auth_mode":       refreshed.AuthMode,
		"rate_limit_qps":  refreshed.RateLimitQps,
	})

	return &v1.UpdateRes{
		App:         s.toAppItem(refreshed, ws.Slug, newPool.Slug, newPool.DriverType),
		AccessToken: plainAccessToken,
	}, nil
}

// Delete 删除应用（仅 workspace_owner 或 super_admin 可操作），按 keep_data 决定是否回收内置数据与 PG Schema。
func (s *Service) Delete(ctx context.Context, req *v1.DeleteReq) (*v1.DeleteRes, error) {
	ws, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleOwner, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}

	if appRec.AssignedNodeId > 0 {
		if n := s.getNodeByID(ctx, appRec.AssignedNodeId); n != nil {
			if s.hub.IsOnline(n.NodeUid) {
				_ = s.hub.CallControl(ctx, n.NodeUid, tunnel.CmdDeleteApp, tunnel.DeleteAppRequest{
					AppID:         appRec.Id,
					WorkspaceSlug: ws.Slug,
					AppSlug:       appRec.Slug,
				}, nil)
				s.hub.UnmarkAppHosted(n.NodeUid, appRec.Id)
			} else {
				recordStaleCleanup(n.NodeUid, staleAppCleanup{
					AppID:         appRec.Id,
					WorkspaceSlug: ws.Slug,
					AppSlug:       appRec.Slug,
				})
			}
		}
	}

	if !req.KeepData {
		_ = appdata.DefaultKVStore().PurgeApp(ctx, appRec.Id)
		_, _ = dao.AppKv.Ctx(ctx).Where(do.AppKv{AppId: appRec.Id}).Delete()
		_, _ = dao.AppCollectionItems.Ctx(ctx).Where(do.AppCollectionItems{AppId: appRec.Id}).Delete()
		_ = appstorage.New().PurgeAppFiles(ctx, appRec.Id)
		_ = staticsite.New().ClearStaticSite(ctx, appRec.Id)
		if appRec.EnablePostgres && appRec.PgSchemaName != "" {
			_ = s.pgSchemaSvc.DropWithNodeID(ctx, ws.Id, appRec.Id, appRec.PgSchemaName, appRec.PgNodeId, appRec.PgDsnCipher)
		}
	}

	_, err = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appRec.Id}).Delete()
	if err != nil {
		return nil, gerror.Wrap(err, "删除应用失败")
	}
	audit.Record(ctx, "app.delete", "app", ws.Slug+"/"+appRec.Slug, map[string]any{
		"keep_data": req.KeepData,
	})
	return &v1.DeleteRes{Deleted: true}, nil
}

// SetEnv 批量写入或删除应用加密环境变量（AES-256-GCM 密文存储，永不回显明文）。
func (s *Service) SetEnv(ctx context.Context, req *v1.SetEnvReq) (*v1.SetEnvRes, error) {
	_, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeEnvWrite)
	if err != nil {
		return nil, err
	}

	for rawKey, valPtr := range req.Vars {
		key := strings.TrimSpace(rawKey)
		if key == "" || key == "FNDECK_DATA_TOKEN" || key == "PORT" {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "禁止修改系统保留环境变量："+key)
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
	changedKeys := make([]string, 0, len(req.Vars))
	for k := range req.Vars {
		changedKeys = append(changedKeys, strings.TrimSpace(k))
	}
	audit.Record(ctx, "app.env.update", "app", req.Ws+"/"+appRec.Slug, map[string]any{
		"changed_keys": changedKeys,
	})
	return &v1.SetEnvRes{EnvKeys: keys}, nil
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
	return appRec, nil
}

// ResolveAppForInternal 供 MCP、网关等内部模块复用权限校验并解析应用实体。
func (s *Service) ResolveAppForInternal(ctx context.Context, wsSlug, appSlug, minRole, scope string) (*entity.Workspaces, *entity.Apps, *entity.NodePools, error) {
	return s.resolveApp(ctx, wsSlug, appSlug, minRole, scope)
}

func (s *Service) resolveApp(ctx context.Context, wsSlug, appSlug, minRole, scope string) (*entity.Workspaces, *entity.Apps, *entity.NodePools, error) {
	ws, _, err := s.wsSvc.RequireWorkspaceRole(ctx, wsSlug, minRole, scope)
	if err != nil {
		return nil, nil, nil, err
	}
	var appRec *entity.Apps
	err = dao.Apps.Ctx(ctx).
		Where(do.Apps{WorkspaceId: ws.Id, Slug: strings.ToLower(strings.TrimSpace(appSlug))}).
		Scan(&appRec)
	if err != nil {
		return nil, nil, nil, gerror.Wrap(err, "查询应用失败")
	}
	if appRec == nil {
		return nil, nil, nil, gerror.NewCode(gcode.CodeNotFound, "应用不存在")
	}
	var pool *entity.NodePools
	_ = dao.NodePools.Ctx(ctx).Where(do.NodePools{Id: appRec.PoolId}).Scan(&pool)
	if pool == nil {
		pool = &entity.NodePools{}
	}
	return ws, appRec, pool, nil
}

func (s *Service) listEnvKeys(ctx context.Context, appID int64) ([]string, error) {
	var envs []*entity.AppEnvs
	err := dao.AppEnvs.Ctx(ctx).
		Where(do.AppEnvs{AppId: appID}).
		OrderAsc(dao.AppEnvs.Columns().EnvKey).
		Scan(&envs)
	if err != nil {
		return nil, gerror.Wrap(err, "查询环境变量键名列表失败")
	}
	keys := make([]string, 0, len(envs))
	for _, e := range envs {
		if e.EnvKey == "FNDECK_DATA_TOKEN" {
			continue
		}
		keys = append(keys, e.EnvKey)
	}
	return keys, nil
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
		Status:          a.Status,
		Replicas:        s.hub.GetAppReplicas(a.Id),
		RateLimitQps:    a.RateLimitQps,
		ScaleConfig:     parseScaleConfig(a.ScaleConfigJson, driverType),
		CreatedAt:       crt,
	}
}

func toReleaseItem(r *entity.AppReleases) v1.ReleaseItem {
	crt := ""
	if r.CreatedAt != nil && !r.CreatedAt.IsZero() {
		crt = r.CreatedAt.Time.Format(time.RFC3339)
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
func normalizeScaleConfig(in *v1.ScaleConfig, driverType string) v1.ScaleConfig {
	cfg := v1.ScaleConfig{
		MinScale:    0,
		MaxScale:    5,
		Concurrency: 20,
		IdleTimeout: 600,
		CPUCores:    0.5,
		MemoryMB:    256,
		TimeoutSec:  30,
	}
	if in != nil {
		if in.MinScale >= 0 && in.MinScale <= 5 {
			cfg.MinScale = in.MinScale
		}
		if in.MaxScale >= 1 && in.MaxScale <= 20 {
			cfg.MaxScale = in.MaxScale
		}
		if in.Concurrency >= 1 && in.Concurrency <= 200 {
			cfg.Concurrency = in.Concurrency
		}
		if in.IdleTimeout >= 30 && in.IdleTimeout <= 86400 {
			cfg.IdleTimeout = in.IdleTimeout
		}
		if in.CPUCores > 0 && in.CPUCores <= 4 {
			cfg.CPUCores = in.CPUCores
		}
		if in.MemoryMB >= 64 && in.MemoryMB <= 4096 {
			cfg.MemoryMB = in.MemoryMB
		}
		if in.TimeoutSec >= 1 && in.TimeoutSec <= 300 {
			cfg.TimeoutSec = in.TimeoutSec
		}
	}
	// 纯 Docker 驱动仅支持 0↔1 唤醒或常驻，强制 max_scale=1
	if driverType == consts.DriverDocker {
		cfg.MaxScale = 1
		if cfg.MinScale > 1 {
			cfg.MinScale = 1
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
