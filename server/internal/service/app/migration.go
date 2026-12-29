package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/appdata"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	svcDataPool "github.com/ayflying/fndeck/server/internal/service/datapool"
	"github.com/ayflying/fndeck/server/internal/service/dataproxy"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	svcNode "github.com/ayflying/fndeck/server/internal/service/node"
	"github.com/ayflying/fndeck/server/internal/service/pgschema"
	"github.com/ayflying/fndeck/server/internal/service/policy"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	defaultMigrationMaxRetries = 3
	migrationRunTimeout        = 30 * time.Minute
)

var (
	// migrationRetryBaseDelay 控制迁移阶段失败自动重试的基础退避时间（单元测试可缩短以加快执行）。
	migrationRetryBaseDelay = 2 * time.Second

	// migrationStageHook 仅供集成/单元测试按阶段注入故障，用于确定性验证自动重试与自动回退逻辑；生产环境恒为 nil。
	migrationHookMu    sync.RWMutex
	migrationStageHook func(stage string, attempt int) error
)

// SetMigrationTestHook 注册或清除测试用阶段故障注入钩子与重试基础延迟。
func SetMigrationTestHook(delay time.Duration, fn func(stage string, attempt int) error) {
	migrationHookMu.Lock()
	if delay > 0 {
		migrationRetryBaseDelay = delay
	} else {
		migrationRetryBaseDelay = 2 * time.Second
	}
	migrationStageHook = fn
	migrationHookMu.Unlock()
}

func runMigrationHook(stage string, attempt int) error {
	migrationHookMu.RLock()
	fn := migrationStageHook
	migrationHookMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn(stage, attempt)
}

func currentRetryDelay(attempt int) time.Duration {
	migrationHookMu.RLock()
	base := migrationRetryBaseDelay
	migrationHookMu.RUnlock()
	if attempt <= 1 {
		return base
	}
	// 指数退避：1x, 2x, 4x
	return base * time.Duration(1<<(attempt-1))
}

// StartMigration 校验权限、目标节点池可达性与自动解析目标数据节点后，
// 锁定应用并启动后台异步跨节点池迁移任务（全程自动重试，重试耗尽自动回退且不丢失任何源数据）。
func (s *Service) StartMigration(ctx context.Context, req *v1.MigrateReq) (*v1.MigrateRes, error) {
	ws, appRec, sourcePool, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}

	targetSlug := strings.TrimSpace(req.TargetPoolSlug)
	if targetSlug == "" {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "必须指定迁移目标节点池")
	}
	if targetSlug == sourcePool.Slug {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "目标节点池与当前所在节点池相同，无需迁移")
	}

	var effPolicy *policy.EffectivePolicy
	if !authUser.IsSuperAdmin() {
		effPolicy, err = policy.ResolveUserPolicy(ctx, authUser.UserId)
		if err != nil {
			return nil, gerror.Wrap(err, "加载用户组配额策略失败")
		}
	}

	var targetPool *entity.NodePools
	if err = dao.NodePools.Ctx(ctx).Where(do.NodePools{Slug: targetSlug}).Scan(&targetPool); err != nil {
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

	// 预检目标计算节点池必须至少存在一台在线节点，避免进入锁定状态后才发现无节点可用
	targetNode, err := s.nodeSvc.SelectOnlineNode(ctx, targetPool.Id)
	if err != nil || targetNode == nil {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "目标节点池当前没有在线算力节点，无法发起迁移")
	}

	// 自动解析目标 PG / Redis 数据节点（完全跟随目标算力池默认数据池 -> 平台默认数据池，无需人工选择）
	var (
		targetPGNodeID    int64
		migratePG         bool
		targetRedisNodeID int64
		migrateRedis      bool
	)
	if appRec.EnablePostgres {
		pickedPG, pickErr := s.dataPoolSvc.SelectNodeForNewApp(ctx, authUser, ws.Id, consts.DataEnginePG, "", targetPool.DefaultPgPoolId)
		if pickErr != nil {
			return nil, gerror.Wrap(pickErr, "自动解析目标 PostgreSQL 数据节点失败")
		}
		if pickedPG != nil {
			targetPGNodeID = pickedPG.Id
		}
		// 若目标计算池配置了默认 PG 池但当前无在线节点，且应用原本就绑定了外部 PG 节点，则直接阻断避免降级回主库丢失隔离
		if targetPool.DefaultPgPoolId > 0 && targetPGNodeID == 0 {
			return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "目标节点池绑定的默认 PostgreSQL 数据池当前暂无在线节点，请稍后重试")
		}
		srcPGDSN, sErr := resolvePGAdminDSNByNodeID(ctx, appRec.Id, appRec.PgNodeId)
		dstPGDSN, dErr := resolvePGAdminDSNByNodeID(ctx, appRec.Id, targetPGNodeID)
		if sErr != nil {
			return nil, gerror.Wrap(sErr, "解析源 PostgreSQL 连接串失败")
		}
		if dErr != nil {
			return nil, gerror.Wrap(dErr, "解析目标 PostgreSQL 连接串失败")
		}
		migratePG = pgschema.HostAndDBOfDSN(srcPGDSN) != pgschema.HostAndDBOfDSN(dstPGDSN)
	}

	pickedRedis, pickErr := s.dataPoolSvc.SelectNodeForNewApp(ctx, authUser, ws.Id, consts.DataEngineRedis, "", targetPool.DefaultRedisPoolId)
	if pickErr != nil {
		return nil, gerror.Wrap(pickErr, "自动解析目标 Redis 数据节点失败")
	}
	if pickedRedis != nil {
		targetRedisNodeID = pickedRedis.Id
	}
	if targetPool.DefaultRedisPoolId > 0 && targetRedisNodeID == 0 {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "目标节点池绑定的默认 Redis 数据池当前暂无在线节点，请稍后重试")
	}
	var effSrcRedisID, effDstRedisID int64
	migrateRedis, effSrcRedisID, effDstRedisID = shouldMigrateRedisKV(ctx, appRec.RedisNodeId, targetRedisNodeID)

	// 原子抢占应用状态为 migrating，同时由 app_migrations 部分唯一索引兜底防并发重入
	sourceStatus := appRec.Status
	if sourceStatus == "" || sourceStatus == consts.AppStatusMigrating {
		if appRec.ActiveReleaseId > 0 {
			sourceStatus = consts.AppStatusSleeping
		} else {
			sourceStatus = consts.AppStatusCreated
		}
	}
	res, err := dao.Apps.Ctx(ctx).
		Where(do.Apps{Id: appRec.Id}).
		WhereNot(dao.Apps.Columns().Status, consts.AppStatusMigrating).
		Data(do.Apps{Status: consts.AppStatusMigrating}).
		Update()
	if err != nil {
		return nil, gerror.Wrap(err, "锁定应用迁移状态失败")
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return nil, migrationguard.ErrAppMigrating()
	}

	initLog := formatMigLog(fmt.Sprintf(
		"迁移任务已创建：%s -> %s（目标算力节点 %s；PG 搬迁=%v，Redis KV 搬迁=%v）",
		sourcePool.Slug, targetPool.Slug, targetNode.Name, migratePG, migrateRedis,
	))

	migID, err := dao.AppMigrations.Ctx(ctx).Data(do.AppMigrations{
		AppId:                 appRec.Id,
		WorkspaceId:           ws.Id,
		OperatorUserId:        authUser.UserId,
		SourcePoolId:          sourcePool.Id,
		TargetPoolId:          targetPool.Id,
		SourcePoolSlug:        sourcePool.Slug,
		TargetPoolSlug:        targetPool.Slug,
		SourceNodeId:          appRec.AssignedNodeId,
		TargetNodeId:          targetNode.Id,
		SourcePgNodeId:        appRec.PgNodeId,
		TargetPgNodeId:        targetPGNodeID,
		SourceRedisNodeId:     effSrcRedisID,
		TargetRedisNodeId:     effDstRedisID,
		SourceStatus:          sourceStatus,
		SourceScaleConfigJson: appRec.ScaleConfigJson,
		MigratePg:             migratePG,
		MigrateRedis:          migrateRedis,
		DataFrozen:            false,
		Status:                consts.MigrationStatusRunning,
		Stage:                 consts.MigrationStagePreflight,
		Progress:              5,
		RetryCount:            0,
		MaxRetries:            defaultMigrationMaxRetries,
		LogsText:              initLog,
		StartedAt:             gtime.Now(),
	}).InsertAndGetId()
	if err != nil {
		// 若唯一索引冲突或其他插入错误，立刻解除 apps 锁定状态
		_, _ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appRec.Id}).Data(do.Apps{Status: sourceStatus}).Update()
		return nil, gerror.Wrap(err, "创建应用迁移任务记录失败")
	}

	var migRec *entity.AppMigrations
	_ = dao.AppMigrations.Ctx(ctx).Where(do.AppMigrations{Id: migID}).Scan(&migRec)

	audit.Record(ctx, "app.migrate.start", "app", ws.Slug+"/"+appRec.Slug, map[string]any{
		"migration_id":  migID,
		"source_pool":   sourcePool.Slug,
		"target_pool":   targetPool.Slug,
		"migrate_pg":    migratePG,
		"migrate_redis": migrateRedis,
	})

	// 启动独立后台协程推进迁移状态机（不绑定 HTTP 请求生命周期，断开页面仍完整执行）
	go s.executeMigrationAsync(migID)

	return &v1.MigrateRes{
		Migration: toAppMigrationItem(migRec),
	}, nil
}

// ListMigrations 返回应用当前正在进行的迁移任务（若有）以及最近 15 条历史迁移记录。
func (s *Service) ListMigrations(ctx context.Context, req *v1.ListMigrationsReq) (*v1.ListMigrationsRes, error) {
	_, appRec, _, err := s.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}
	var list []*entity.AppMigrations
	if err = dao.AppMigrations.Ctx(ctx).
		Where(do.AppMigrations{AppId: appRec.Id}).
		OrderDesc(dao.AppMigrations.Columns().Id).
		Limit(15).
		Scan(&list); err != nil {
		return nil, gerror.Wrap(err, "查询应用迁移记录失败")
	}
	items := make([]v1.AppMigrationItem, 0, len(list))
	var active *v1.AppMigrationItem
	for _, r := range list {
		it := toAppMigrationItem(r)
		if r.Status == consts.MigrationStatusRunning && active == nil {
			cp := it
			active = &cp
		}
		items = append(items, it)
	}
	return &v1.ListMigrationsRes{
		Active: active,
		Items:  items,
	}, nil
}

// RecoverInterruptedMigrations 在 Hub 进程启动时自动扫描因进程崩溃/重启而中断的 running 迁移任务，
// 统一执行安全回退与解锁，避免任何应用永久卡死在 migrating 状态或源库角色停留在 NOLOGIN。
func (s *Service) RecoverInterruptedMigrations(ctx context.Context) {
	var running []*entity.AppMigrations
	if err := dao.AppMigrations.Ctx(ctx).
		Where(do.AppMigrations{Status: consts.MigrationStatusRunning}).
		Scan(&running); err == nil {
		for _, mig := range running {
			g.Log().Warningf(ctx, "检测到未完成的跨池迁移任务 migration_id=%d app_id=%d，自动执行安全回退与解锁", mig.Id, mig.AppId)
			s.rollbackMigration(ctx, mig, nil, "Hub 服务重启导致迁移中断，已自动回退至源节点池并保持源数据完整")
		}
	}

	// 兜底清理：若存在处于 migrating 状态但无任何 running 迁移任务的应用，恢复其可用状态
	var stuckApps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{Status: consts.AppStatusMigrating}).Scan(&stuckApps); err == nil {
		for _, a := range stuckApps {
			cnt, _ := dao.AppMigrations.Ctx(ctx).Where(do.AppMigrations{
				AppId:  a.Id,
				Status: consts.MigrationStatusRunning,
			}).Count()
			if cnt > 0 {
				continue
			}
			fallback := consts.AppStatusCreated
			if a.ActiveReleaseId > 0 {
				fallback = consts.AppStatusSleeping
			}
			_, _ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: a.Id}).Data(do.Apps{Status: fallback}).Update()
			migrationguard.SetAppDataFrozen(ctx, a.Id, false)
			g.Log().Warningf(ctx, "已自动解锁无活跃迁移任务的异常应用 app_id=%d，恢复状态为 %s", a.Id, fallback)
		}
	}
}

// migrationExecState 记录单次后台迁移运行期产生的目标侧临时资源，便于任一阶段失败时精准彻底回退。
type migrationExecState struct {
	ws                 *entity.Workspaces
	appRec             *entity.Apps
	targetPool         *entity.NodePools
	targetNode         *entity.Nodes
	srcPGAdminDSN      string
	dstPGAdminDSN      string
	newPgDsnCipher     string
	srcPGRoleFrozen    bool
	targetPGCreated    bool
	targetRedisCopied  bool
	targetDeployed     bool
	dataRefreshedNodes []*entity.Nodes
}

func (s *Service) executeMigrationAsync(migID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), migrationRunTimeout)
	defer cancel()

	var mig *entity.AppMigrations
	if err := dao.AppMigrations.Ctx(ctx).Where(do.AppMigrations{Id: migID}).Scan(&mig); err != nil || mig == nil {
		return
	}

	state := &migrationExecState{}
	defer func() {
		if r := recover(); r != nil {
			g.Log().Errorf(ctx, "迁移任务 migration_id=%d 发生未预期 panic: %v", migID, r)
			s.rollbackMigration(ctx, mig, state, fmt.Sprintf("迁移过程发生内部异常(%v)，已自动回退", r))
		}
	}()

	// 加载完整上下文
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: mig.WorkspaceId}).Scan(&state.ws); err != nil || state.ws == nil {
		s.rollbackMigration(ctx, mig, state, "所属工作空间不存在")
		return
	}
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: mig.AppId}).Scan(&state.appRec); err != nil || state.appRec == nil {
		s.rollbackMigration(ctx, mig, state, "待迁移应用不存在")
		return
	}
	if err := dao.NodePools.Ctx(ctx).Where(do.NodePools{Id: mig.TargetPoolId}).Scan(&state.targetPool); err != nil || state.targetPool == nil {
		s.rollbackMigration(ctx, mig, state, "目标节点池不存在")
		return
	}
	state.targetNode = s.getNodeByID(ctx, mig.TargetNodeId)

	// ==================== 阶段 1：预检与数据冻结策略 ====================
	s.updateMigStage(ctx, mig, consts.MigrationStagePreflight, 10, "开始执行迁移前环境预检...")
	if err := runMigrationHook(consts.MigrationStagePreflight, 1); err != nil {
		s.rollbackMigration(ctx, mig, state, "预检失败："+err.Error())
		return
	}

	if mig.MigratePg {
		var err error
		state.srcPGAdminDSN, err = resolvePGAdminDSNByNodeID(ctx, mig.AppId, mig.SourcePgNodeId)
		if err != nil {
			s.rollbackMigration(ctx, mig, state, "解析源 PG 实例失败："+err.Error())
			return
		}
		state.dstPGAdminDSN, err = resolvePGAdminDSNByNodeID(ctx, mig.AppId, mig.TargetPgNodeId)
		if err != nil {
			s.rollbackMigration(ctx, mig, state, "解析目标 PG 实例失败："+err.Error())
			return
		}
	}

	needDataFreeze := mig.MigratePg || mig.MigrateRedis
	if needDataFreeze {
		s.setMigDataFrozen(ctx, mig, true)
		s.appendMigLog(ctx, mig, "本次迁移涉及跨实例数据搬迁，已开启短暂维护冻结窗口（网关/数据API/定时任务暂停写入），确保零脏写与数据完整")
	} else {
		s.appendMigLog(ctx, mig, "本次迁移源/目标共享同一数据层，启用零停机平滑切换模式（旧容器持续服务直至新节点就绪切流）")
	}

	// ==================== 阶段 2：独立 PostgreSQL Schema 搬迁（自动重试） ====================
	if mig.MigratePg {
		s.updateMigStage(ctx, mig, consts.MigrationStageMigratePG, 25, "准备冻结源数据库写入并迁移独立 PostgreSQL Schema...")
		roleName := pgschema.RoleNameForApp(state.ws.Id, state.appRec.Id)
		if err := s.pgSchemaSvc.SetRoleLogin(ctx, state.srcPGAdminDSN, roleName, false); err != nil {
			s.rollbackMigration(ctx, mig, state, "冻结源 PostgreSQL 角色连接失败："+err.Error())
			return
		}
		state.srcPGRoleFrozen = true

		err := s.runStageWithRetry(ctx, mig, consts.MigrationStageMigratePG, func(attempt int) error {
			// 重试前先彻底清理目标端残留的半成品 Schema，保证每次重试幂等干净
			if state.targetPGCreated {
				_ = s.pgSchemaSvc.DropOnDSN(ctx, state.ws.Id, state.appRec.Id, state.appRec.PgSchemaName, state.dstPGAdminDSN)
				state.targetPGCreated = false
			}
			prov, pErr := s.pgSchemaSvc.ProvisionOnDSN(ctx, state.ws.Id, state.appRec.Id, state.dstPGAdminDSN)
			if pErr != nil {
				return gerror.Wrap(pErr, "在目标 PG 实例初始化独立 Schema 与角色失败")
			}
			state.targetPGCreated = true
			state.newPgDsnCipher = prov.DSNCipher

			_, mErr := s.pgSchemaSvc.MigrateSchema(ctx, state.srcPGAdminDSN, state.dstPGAdminDSN, prov.SchemaName, prov.RoleName, func(msg string) {
				s.appendMigLog(ctx, mig, msg)
			})
			if mErr != nil {
				return mErr
			}
			return nil
		})
		if err != nil {
			s.rollbackMigration(ctx, mig, state, "PostgreSQL 数据迁移多次重试后仍失败："+err.Error())
			return
		}
		s.updateMigStage(ctx, mig, consts.MigrationStageMigratePG, 45, "独立 PostgreSQL Schema 迁移与逐表行数校验已完成")
	}

	// ==================== 阶段 3：Redis KV 数据搬迁（自动重试） ====================
	if mig.MigrateRedis {
		s.updateMigStage(ctx, mig, consts.MigrationStageMigrateRedis, 50, "开始搬迁应用内置 Redis KV 数据与 TTL...")
		srcRDB := resolveRedisClientByEffectiveNodeID(ctx, mig.SourceRedisNodeId)
		dstRDB := resolveRedisClientByEffectiveNodeID(ctx, mig.TargetRedisNodeId)

		err := s.runStageWithRetry(ctx, mig, consts.MigrationStageMigrateRedis, func(attempt int) error {
			if state.targetRedisCopied {
				_ = purgeRedisAppKVOnClient(ctx, dstRDB, state.appRec.Id)
				state.targetRedisCopied = false
			}
			copied, cErr := copyRedisAppKV(ctx, srcRDB, dstRDB, state.appRec.Id, func(msg string) {
				s.appendMigLog(ctx, mig, msg)
			})
			if copied > 0 {
				state.targetRedisCopied = true
			}
			return cErr
		})
		if err != nil {
			s.rollbackMigration(ctx, mig, state, "Redis KV 迁移多次重试后仍失败："+err.Error())
			return
		}
		s.updateMigStage(ctx, mig, consts.MigrationStageMigrateRedis, 65, "应用内置 Redis KV 迁移与校验已完成")
	}

	// ==================== 阶段 4：在目标算力节点预热部署容器（自动重试） ====================
	isDataOnlyMigration := mig.SourcePoolId == mig.TargetPoolId && (mig.SourceNodeId == mig.TargetNodeId || mig.TargetNodeId == 0)
	newScaleCfg := parseScaleConfig(state.appRec.ScaleConfigJson, state.targetPool.DriverType)
	newScaleBytes, _ := json.Marshal(newScaleCfg)
	finalAppStatus := mig.SourceStatus

	if isDataOnlyMigration {
		// 同计算池纯数据集群迁移（如 PG 16 -> PG 19 / Redis 7 -> Redis 8）：
		// - 容器不搬家，不破坏多节点 app_deployments；
		// - 若数据搬迁导致应用就近数据代理地址（FNDECK_DATA_URL，由托管数据节点 Agent 提供）发生变化，
		//   就地原地刷新全部承载节点的 FNDECK_DATA_URL 与出网放行规则；若就近代理地址未变则无需重启容器。
		candidate := *state.appRec
		if mig.TargetPgNodeId != mig.SourcePgNodeId || mig.MigratePg {
			candidate.PgNodeId = mig.TargetPgNodeId
		}
		if state.newPgDsnCipher != "" {
			candidate.PgDsnCipher = state.newPgDsnCipher
		}
		if mig.TargetRedisNodeId != mig.SourceRedisNodeId || mig.MigrateRedis {
			candidate.RedisNodeId = mig.TargetRedisNodeId
		}
		_, oldProxyBase := dataproxy.Default().ResolveAppDataBaseURL(ctx, state.appRec)
		_, newProxyBase := dataproxy.Default().ResolveAppDataBaseURL(ctx, &candidate)
		needRefreshDataURL := state.appRec.ActiveReleaseId > 0 && oldProxyBase != newProxyBase
		if !needRefreshDataURL {
			reason := "同计算池数据迁移无需重启容器（切流后代理快照自动指向新数据集群）"
			s.updateMigStage(ctx, mig, consts.MigrationStageDeployTarget, 85, reason)
		} else {
			s.updateMigStage(ctx, mig, consts.MigrationStageDeployTarget, 70, "就近数据代理节点已变更，正在同步刷新全部承载节点的 FNDECK_DATA_URL 与出网放行规则...")
			var activeRel *entity.AppReleases
			if err := dao.AppReleases.Ctx(ctx).Where(do.AppReleases{Id: state.appRec.ActiveReleaseId}).Scan(&activeRel); err != nil || activeRel == nil {
				s.rollbackMigration(ctx, mig, state, "加载应用当前活跃版本记录失败")
				return
			}
			deployNodes := s.collectOnlineDeploymentNodesForDataRefresh(ctx, state.appRec, state.targetNode)
			if len(deployNodes) == 0 {
				s.appendMigLog(ctx, mig, "提示：当前无在线算力节点可立即刷新，节点恢复重连或下次自愈唤醒时将自动注入新 FNDECK_DATA_URL")
				s.updateMigStage(ctx, mig, consts.MigrationStageDeployTarget, 85, "已跳过离线算力节点容器刷新，准备执行切流")
			} else {
				err := s.runStageWithRetry(ctx, mig, consts.MigrationStageDeployTarget, func(attempt int) error {
					for _, dn := range deployNodes {
						cCopy := candidate
						cCopy.AssignedNodeId = dn.Id
						applyRes, dErr := s.dispatchReleaseToSpecificNode(ctx, state.ws, &cCopy, activeRel, dn, nil)
						if dErr != nil {
							return gerror.Wrapf(dErr, "在算力节点 %s 刷新容器 FNDECK_DATA_URL 失败", dn.Name)
						}
						state.dataRefreshedNodes = append(state.dataRefreshedNodes, dn)
						if applyRes != nil && applyRes.Status == consts.AppStatusRunning {
							finalAppStatus = consts.AppStatusRunning
						}
					}
					return nil
				})
				if err != nil {
					s.rollbackMigration(ctx, mig, state, "刷新容器 FNDECK_DATA_URL 多次重试后仍失败："+err.Error())
					return
				}
				s.updateMigStage(ctx, mig, consts.MigrationStageDeployTarget, 85, fmt.Sprintf("已完成 %d 台在线算力节点的容器 FNDECK_DATA_URL 与出网放行规则刷新", len(deployNodes)))
			}
		}
	} else if state.appRec.ActiveReleaseId > 0 {
		s.updateMigStage(ctx, mig, consts.MigrationStageDeployTarget, 70, fmt.Sprintf("开始在目标节点池 %s 部署活跃版本...", state.targetPool.Slug))
		var activeRel *entity.AppReleases
		if err := dao.AppReleases.Ctx(ctx).Where(do.AppReleases{Id: state.appRec.ActiveReleaseId}).Scan(&activeRel); err != nil || activeRel == nil {
			s.rollbackMigration(ctx, mig, state, "加载应用当前活跃版本记录失败")
			return
		}

		// 构造虚拟候选应用副本（不提前污染数据库 apps 主表），注入新 PG 连接串与目标池扩缩容规格
		candidate := *state.appRec
		candidate.PoolId = state.targetPool.Id
		candidate.ScaleConfigJson = string(newScaleBytes)
		if mig.MigratePg && state.newPgDsnCipher != "" {
			candidate.PgDsnCipher = state.newPgDsnCipher
			candidate.PgNodeId = mig.TargetPgNodeId
		}

		var applyRes *tunnel.ApplyReleaseResult
		err := s.runStageWithRetry(ctx, mig, consts.MigrationStageDeployTarget, func(attempt int) error {
			// 若首次选定的目标节点在重试期间掉线，自动在目标池内重选负载最轻的在线节点
			if state.targetNode == nil || !s.hub.IsOnline(state.targetNode.NodeUid) {
				nextNode, selErr := s.nodeSvc.SelectOnlineNode(ctx, state.targetPool.Id)
				if selErr != nil || nextNode == nil {
					return gerror.New("目标节点池当前无在线可用算力节点")
				}
				state.targetNode = nextNode
				_, _ = dao.AppMigrations.Ctx(ctx).Where(do.AppMigrations{Id: mig.Id}).Data(do.AppMigrations{TargetNodeId: nextNode.Id}).Update()
				s.appendMigLog(ctx, mig, fmt.Sprintf("重新选择目标在线算力节点：%s(%s)", nextNode.Name, nextNode.NodeUid))
			}
			candidate.AssignedNodeId = state.targetNode.Id
			res, dErr := s.dispatchReleaseToSpecificNode(ctx, state.ws, &candidate, activeRel, state.targetNode, nil)
			if dErr != nil {
				return dErr
			}
			applyRes = res
			state.targetDeployed = true
			return nil
		})
		if err != nil {
			s.rollbackMigration(ctx, mig, state, "目标节点部署容器多次重试后仍失败："+err.Error())
			return
		}
		if applyRes != nil && applyRes.Status != "" {
			finalAppStatus = applyRes.Status
		} else if newScaleCfg.MinScale > 0 {
			finalAppStatus = consts.AppStatusRunning
		} else {
			finalAppStatus = consts.AppStatusSleeping
		}
		s.updateMigStage(ctx, mig, consts.MigrationStageDeployTarget, 85, fmt.Sprintf("目标节点 %s 容器已部署就绪（状态：%s）", state.targetNode.Name, finalAppStatus))
	} else {
		// 尚未发版的应用：仅确保目标节点已确定并归一化新池扩缩容配置
		if state.targetNode == nil {
			if nextNode, selErr := s.nodeSvc.SelectOnlineNode(ctx, state.targetPool.Id); selErr == nil && nextNode != nil {
				state.targetNode = nextNode
			}
		}
		s.updateMigStage(ctx, mig, consts.MigrationStageDeployTarget, 85, "应用尚未发布代码/镜像版本，跳过容器部署阶段")
	}

	// ==================== 阶段 5：原子切流提交（Cutover） ====================
	s.updateMigStage(ctx, mig, consts.MigrationStageCutover, 90, "目标侧全部资源校验通过，执行原子切流更新应用路由...")
	if err := runMigrationHook(consts.MigrationStageCutover, 1); err != nil {
		s.rollbackMigration(ctx, mig, state, "原子切流前校验失败："+err.Error())
		return
	}

	cutoverData := do.Apps{
		Status: finalAppStatus,
	}
	if !isDataOnlyMigration {
		cutoverData.PoolId = state.targetPool.Id
		cutoverData.ScaleConfigJson = string(newScaleBytes)
		if state.targetNode != nil {
			cutoverData.AssignedNodeId = state.targetNode.Id
		}
	}
	if state.appRec.EnablePostgres {
		cutoverData.PgNodeId = mig.TargetPgNodeId
		if mig.MigratePg && state.newPgDsnCipher != "" {
			cutoverData.PgDsnCipher = state.newPgDsnCipher
		}
	}
	if mig.TargetRedisNodeId != mig.SourceRedisNodeId || mig.MigrateRedis {
		cutoverData.RedisNodeId = mig.TargetRedisNodeId
	}

	if _, err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: state.appRec.Id}).Data(cutoverData).Update(); err != nil {
		s.rollbackMigration(ctx, mig, state, "原子切换应用路由落库失败："+err.Error())
		return
	}
	// 若本次切换了独立 PG 实例，立即关闭 Hub 内缓存的旧租户连接池，确保后续 HTTP SQL 与计费采样直指新 PG 集群
	if mig.MigratePg && strings.TrimSpace(state.appRec.PgDsnCipher) != "" {
		pgschema.CloseTenantPool(state.appRec.PgDsnCipher)
	}
	// 先解除数据冻结窗口并失效本地/多副本缓存，再触发边缘网关快照广播，确保边缘快照携带未冻结状态
	if mig.DataFrozen {
		s.setMigDataFrozen(ctx, mig, false)
	}
	// 跨计算节点池迁移时同步替换 app_deployments；纯数据集群迁移保留原有多节点算力拓扑不变
	if !isDataOnlyMigration && state.targetNode != nil {
		s.replacePrimaryDeployment(ctx, state.appRec.Id, state.targetNode.Id, newScaleCfg, finalAppStatus)
	} else {
		tunnel.DefaultGatewayHub().ScheduleSnapshotBroadcast()
	}

	svcDataPool.InvalidateAppCache(state.appRec.Id)
	appdata.InvalidateAppSQLCache(state.appRec.Id)
	dataproxy.Default().ScheduleSync()
	if mig.TargetPgNodeId > 0 {
		svcDataPool.InvalidateCache(mig.TargetPgNodeId)
	}
	if mig.SourcePgNodeId > 0 {
		svcDataPool.InvalidateCache(mig.SourcePgNodeId)
	}
	if mig.SourceRedisNodeId > 0 {
		svcDataPool.InvalidateCache(mig.SourceRedisNodeId)
		clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(mig.SourceRedisNodeId, 10))
	}
	clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(mig.TargetRedisNodeId, 10))
	if isDataOnlyMigration {
		s.appendMigLog(ctx, mig, "原子切流完成，应用数据访问已切换至目标数据集群并恢复正常服务")
	} else {
		s.appendMigLog(ctx, mig, "原子切流完成，应用流量与数据访问已切换至目标节点池并恢复正常服务")
	}

	// ==================== 阶段 6：清理源侧旧资源（尽力而为，绝不回退已成功切流的应用） ====================
	s.updateMigStage(ctx, mig, consts.MigrationStageCleanup, 95, "开始清理源节点池残留容器与旧数据副本...")

	// 6.1 清理源计算节点旧容器（若新旧节点不同）
	if mig.SourceNodeId > 0 && (state.targetNode == nil || mig.SourceNodeId != state.targetNode.Id) {
		if oldNode := s.getNodeByID(ctx, mig.SourceNodeId); oldNode != nil {
			if s.hub.IsOnline(oldNode.NodeUid) {
				if err := s.hub.CallControl(ctx, oldNode.NodeUid, tunnel.CmdDeleteApp, tunnel.DeleteAppRequest{
					AppID:         state.appRec.Id,
					WorkspaceSlug: state.ws.Slug,
					AppSlug:       state.appRec.Slug,
				}, nil); err != nil {
					s.appendMigLog(ctx, mig, "提示：清理源计算节点旧容器失败（将在后续对账清理）："+err.Error())
				} else {
					s.hub.UnmarkAppHosted(oldNode.NodeUid, state.appRec.Id)
					s.appendMigLog(ctx, mig, fmt.Sprintf("已清理源计算节点 %s 上的旧容器", oldNode.Name))
				}
			} else {
				recordStaleCleanup(oldNode.NodeUid, staleAppCleanup{
					AppID:         state.appRec.Id,
					WorkspaceSlug: state.ws.Slug,
					AppSlug:       state.appRec.Slug,
				})
				s.appendMigLog(ctx, mig, fmt.Sprintf("源计算节点 %s 当前离线，已登记待重连自动清理", oldNode.Name))
			}
		}
	}

	// 6.2 清理源 PG 实例旧 Schema/角色
	if mig.MigratePg && state.srcPGAdminDSN != "" {
		if err := s.pgSchemaSvc.DropOnDSN(ctx, state.ws.Id, state.appRec.Id, state.appRec.PgSchemaName, state.srcPGAdminDSN); err != nil {
			s.appendMigLog(ctx, mig, "提示：清理源 PG 旧 Schema 失败（不影响目标运行）："+err.Error())
		} else {
			s.appendMigLog(ctx, mig, fmt.Sprintf("已清理源 PG 实例旧 Schema(%s)", state.appRec.PgSchemaName))
		}
	}

	// 6.3 清理源 Redis 实例旧 KV 键
	if mig.MigrateRedis {
		if srcRDB := resolveRedisClientByEffectiveNodeID(ctx, mig.SourceRedisNodeId); srcRDB != nil {
			if err := purgeRedisAppKVOnClient(ctx, srcRDB, state.appRec.Id); err != nil {
				s.appendMigLog(ctx, mig, "提示：清理源 Redis 旧 KV 失败（不影响目标运行）："+err.Error())
			} else {
				s.appendMigLog(ctx, mig, "已清理源 Redis 实例旧 KV 副本")
			}
		}
	}

	// 标记迁移任务全部圆满完成
	if isDataOnlyMigration {
		s.appendMigLog(ctx, mig, fmt.Sprintf("数据集群平滑迁移全部完成（PG: #%d -> #%d，Redis: #%d -> #%d）", mig.SourcePgNodeId, mig.TargetPgNodeId, mig.SourceRedisNodeId, mig.TargetRedisNodeId))
	} else {
		s.appendMigLog(ctx, mig, fmt.Sprintf("跨节点池迁移全部完成：%s -> %s", mig.SourcePoolSlug, mig.TargetPoolSlug))
	}
	_, _ = dao.AppMigrations.Ctx(ctx).
		Where(do.AppMigrations{Id: mig.Id}).
		Data(do.AppMigrations{
			Status:     consts.MigrationStatusSucceeded,
			Stage:      consts.MigrationStageDone,
			Progress:   100,
			DataFrozen: false,
			FinishedAt: gtime.Now(),
		}).Update()

	audit.Record(ctx, "app.migrate.succeeded", "app", state.ws.Slug+"/"+state.appRec.Slug, map[string]any{
		"migration_id":  mig.Id,
		"source_pool":   mig.SourcePoolSlug,
		"target_pool":   mig.TargetPoolSlug,
		"migrate_pg":    mig.MigratePg,
		"migrate_redis": mig.MigrateRedis,
		"retry_count":   mig.RetryCount,
	})
}

// runStageWithRetry 对单个可重试迁移阶段执行最多 maxRetries 次尝试（含指数退避与实时重试日志落库）。
func (s *Service) runStageWithRetry(ctx context.Context, mig *entity.AppMigrations, stage string, fn func(attempt int) error) error {
	maxAttempts := mig.MaxRetries
	if maxAttempts <= 0 {
		maxAttempts = defaultMigrationMaxRetries
	}
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := runMigrationHook(stage, attempt); err != nil {
			lastErr = err
		} else {
			lastErr = fn(attempt)
		}
		if lastErr == nil {
			return nil
		}
		if attempt < maxAttempts {
			mig.RetryCount++
			wait := currentRetryDelay(attempt)
			s.appendMigLog(ctx, mig, fmt.Sprintf("阶段[%s]第 %d/%d 次执行失败：%v，将于 %s 后自动重试...", stage, attempt, maxAttempts, lastErr, wait))
			_, _ = dao.AppMigrations.Ctx(ctx).
				Where(do.AppMigrations{Id: mig.Id}).
				Data(do.AppMigrations{RetryCount: mig.RetryCount}).
				Update()
			select {
			case <-ctx.Done():
				return gerror.Wrap(ctx.Err(), "迁移上下文已取消或超时")
			case <-time.After(wait):
			}
		} else {
			s.appendMigLog(ctx, mig, fmt.Sprintf("阶段[%s]第 %d/%d 次执行失败（重试已耗尽）：%v", stage, attempt, maxAttempts, lastErr))
		}
	}
	return lastErr
}

// rollbackMigration 在重试耗尽或异常中断时自动回退：
// 1. 彻底清理目标侧已创建的残余容器、PG Schema/角色与 Redis KV；
// 2. 恢复源 PG 角色登录权限（若曾冻结）；
// 3. 解除数据冻结并恢复 apps.status 为迁移前原始状态，保证源侧零数据丢失、可立即恢复服务。
func (s *Service) rollbackMigration(ctx context.Context, mig *entity.AppMigrations, state *migrationExecState, reason string) {
	if mig == nil {
		return
	}
	s.updateMigStage(ctx, mig, consts.MigrationStageRollingBack, mig.Progress, "开始自动回退："+reason)

	var (
		ws     *entity.Workspaces
		appRec *entity.Apps
	)
	if state != nil {
		ws = state.ws
		appRec = state.appRec
	}
	if ws == nil {
		_ = dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: mig.WorkspaceId}).Scan(&ws)
	}
	if appRec == nil {
		_ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: mig.AppId}).Scan(&appRec)
	}

	// 1. 清理目标节点上可能已部署的半成品容器
	if appRec != nil && ws != nil && mig.TargetNodeId > 0 && mig.TargetNodeId != mig.SourceNodeId {
		if state == nil || state.targetDeployed {
			if targetNode := s.getNodeByID(ctx, mig.TargetNodeId); targetNode != nil {
				if s.hub.IsOnline(targetNode.NodeUid) {
					_ = s.hub.CallControl(ctx, targetNode.NodeUid, tunnel.CmdDeleteApp, tunnel.DeleteAppRequest{
						AppID:         appRec.Id,
						WorkspaceSlug: ws.Slug,
						AppSlug:       appRec.Slug,
					}, nil)
					s.hub.UnmarkAppHosted(targetNode.NodeUid, appRec.Id)
				} else {
					recordStaleCleanup(targetNode.NodeUid, staleAppCleanup{
						AppID:         appRec.Id,
						WorkspaceSlug: ws.Slug,
						AppSlug:       appRec.Slug,
					})
				}
				s.appendMigLog(ctx, mig, "回退：已清理目标节点上的残余容器")
			}
		}
	}

	// 2. 清理目标 PG 实例上的半成品 Schema，并恢复源 PG 角色的 LOGIN 权限
	if mig.MigratePg && appRec != nil && ws != nil {
		dstDSN := ""
		srcDSN := ""
		if state != nil {
			dstDSN = state.dstPGAdminDSN
			srcDSN = state.srcPGAdminDSN
		}
		if dstDSN == "" {
			dstDSN, _ = resolvePGAdminDSNByNodeID(ctx, mig.AppId, mig.TargetPgNodeId)
		}
		if srcDSN == "" {
			srcDSN, _ = resolvePGAdminDSNByNodeID(ctx, mig.AppId, mig.SourcePgNodeId)
		}
		if dstDSN != "" && (state == nil || state.targetPGCreated) && pgschema.HostAndDBOfDSN(dstDSN) != pgschema.HostAndDBOfDSN(srcDSN) {
			_ = s.pgSchemaSvc.DropOnDSN(ctx, ws.Id, appRec.Id, appRec.PgSchemaName, dstDSN)
			s.appendMigLog(ctx, mig, "回退：已清理目标 PG 实例上的残余 Schema")
		}
		if srcDSN != "" {
			roleName := pgschema.RoleNameForApp(ws.Id, appRec.Id)
			_ = s.pgSchemaSvc.SetRoleLogin(ctx, srcDSN, roleName, true)
			s.appendMigLog(ctx, mig, "回退：已恢复源 PG 数据库角色登录权限")
		}
		// 若同计算池 PG 迁移在 Stage 4 已向部分承载节点刷新过目标 PG 连接串，回退时同步把原连接串刷回，防止容器指向已被销毁的目标库
		if state != nil && len(state.dataRefreshedNodes) > 0 && appRec.ActiveReleaseId > 0 {
			var activeRel *entity.AppReleases
			if dao.AppReleases.Ctx(ctx).Where(do.AppReleases{Id: appRec.ActiveReleaseId}).Scan(&activeRel) == nil && activeRel != nil {
				seen := make(map[int64]bool, len(state.dataRefreshedNodes))
				for _, dn := range state.dataRefreshedNodes {
					if dn == nil || seen[dn.Id] || !s.hub.IsOnline(dn.NodeUid) {
						continue
					}
					seen[dn.Id] = true
					origCopy := *appRec
					origCopy.AssignedNodeId = dn.Id
					if _, rErr := s.dispatchReleaseToSpecificNode(ctx, ws, &origCopy, activeRel, dn, nil); rErr != nil {
						s.appendMigLog(ctx, mig, fmt.Sprintf("回退提示：恢复节点 %s 原 DATABASE_URL 失败：%v", dn.Name, rErr))
					} else {
						s.appendMigLog(ctx, mig, fmt.Sprintf("回退：已恢复节点 %s 容器的原 DATABASE_URL", dn.Name))
					}
				}
			}
		}
	}

	// 3. 清理目标 Redis 实例上的残余 KV 键（仅在源/目标 Redis 实例确实不同时执行，绝不误删源数据）
	if mig.MigrateRedis && mig.TargetRedisNodeId != mig.SourceRedisNodeId {
		if state == nil || state.targetRedisCopied {
			if dstRDB := resolveRedisClientByEffectiveNodeID(ctx, mig.TargetRedisNodeId); dstRDB != nil {
				_ = purgeRedisAppKVOnClient(ctx, dstRDB, mig.AppId)
				s.appendMigLog(ctx, mig, "回退：已清理目标 Redis 实例上的残余 KV 键")
			}
		}
	}

	// 4. 恢复应用状态并解除数据冻结（apps 路由字段在 cutover 前从未修改，源池与源数据 100% 完好）
	restoreStatus := mig.SourceStatus
	if restoreStatus == "" || restoreStatus == consts.AppStatusMigrating {
		if appRec != nil && appRec.ActiveReleaseId > 0 {
			restoreStatus = consts.AppStatusSleeping
		} else {
			restoreStatus = consts.AppStatusCreated
		}
	}
	_, _ = dao.Apps.Ctx(ctx).
		Where(do.Apps{Id: mig.AppId, Status: consts.AppStatusMigrating}).
		Data(do.Apps{Status: restoreStatus}).
		Update()

	s.setMigDataFrozen(ctx, mig, false)
	svcDataPool.InvalidateAppCache(mig.AppId)
	s.appendMigLog(ctx, mig, fmt.Sprintf("自动回退完成：应用已恢复运行在源节点池 %s（状态：%s），源数据完好无损", mig.SourcePoolSlug, restoreStatus))

	_, _ = dao.AppMigrations.Ctx(ctx).
		Where(do.AppMigrations{Id: mig.Id}).
		Data(do.AppMigrations{
			Status:       consts.MigrationStatusRolledBack,
			Stage:        consts.MigrationStageDone,
			Progress:     100,
			DataFrozen:   false,
			ErrorMessage: reason,
			FinishedAt:   gtime.Now(),
		}).Update()

	if ws != nil && appRec != nil {
		audit.Record(ctx, "app.migrate.rolled_back", "app", ws.Slug+"/"+appRec.Slug, map[string]any{
			"migration_id": mig.Id,
			"source_pool":  mig.SourcePoolSlug,
			"target_pool":  mig.TargetPoolSlug,
			"reason":       reason,
			"retry_count":  mig.RetryCount,
		})
	}
}

func (s *Service) updateMigStage(ctx context.Context, mig *entity.AppMigrations, stage string, progress int, logMsg string) {
	mig.Stage = stage
	mig.Progress = progress
	if logMsg != "" {
		mig.LogsText = appendLogLine(mig.LogsText, logMsg)
	}
	_, _ = dao.AppMigrations.Ctx(ctx).
		Where(do.AppMigrations{Id: mig.Id}).
		Data(do.AppMigrations{
			Stage:    stage,
			Progress: progress,
			LogsText: mig.LogsText,
		}).Update()
}

func (s *Service) appendMigLog(ctx context.Context, mig *entity.AppMigrations, logMsg string) {
	if strings.TrimSpace(logMsg) == "" {
		return
	}
	mig.LogsText = appendLogLine(mig.LogsText, logMsg)
	_, _ = dao.AppMigrations.Ctx(ctx).
		Where(do.AppMigrations{Id: mig.Id}).
		Data(do.AppMigrations{LogsText: mig.LogsText}).
		Update()
}

func (s *Service) setMigDataFrozen(ctx context.Context, mig *entity.AppMigrations, frozen bool) {
	mig.DataFrozen = frozen
	_, _ = dao.AppMigrations.Ctx(ctx).
		Where(do.AppMigrations{Id: mig.Id}).
		Data(do.AppMigrations{DataFrozen: frozen}).
		Update()
	migrationguard.SetAppDataFrozen(ctx, mig.AppId, frozen)
	// 同步触发边缘入口网关与数据节点 Agent 快照推送，确保冻结/解冻窗口秒级一致
	tunnel.DefaultGatewayHub().ScheduleSnapshotBroadcast()
	dataproxy.Default().ScheduleSync()
}

func formatMigLog(msg string) string {
	return fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), strings.TrimSpace(msg))
}

func appendLogLine(existing, msg string) string {
	line := formatMigLog(msg)
	if strings.TrimSpace(existing) == "" {
		return line
	}
	return existing + "\n" + line
}

func toAppMigrationItem(m *entity.AppMigrations) v1.AppMigrationItem {
	if m == nil {
		return v1.AppMigrationItem{}
	}
	started, finished := "", ""
	if m.StartedAt != nil && !m.StartedAt.IsZero() {
		started = m.StartedAt.Time.Format(time.RFC3339)
	}
	if m.FinishedAt != nil && !m.FinishedAt.IsZero() {
		finished = m.FinishedAt.Time.Format(time.RFC3339)
	}
	return v1.AppMigrationItem{
		Id:             m.Id,
		AppId:          m.AppId,
		SourcePoolSlug: m.SourcePoolSlug,
		TargetPoolSlug: m.TargetPoolSlug,
		MigratePg:      m.MigratePg,
		MigrateRedis:   m.MigrateRedis,
		DataFrozen:     m.DataFrozen,
		Status:         m.Status,
		Stage:          m.Stage,
		Progress:       m.Progress,
		RetryCount:     m.RetryCount,
		MaxRetries:     m.MaxRetries,
		ErrorMessage:   m.ErrorMessage,
		LogsText:       m.LogsText,
		StartedAt:      started,
		FinishedAt:     finished,
	}
}
