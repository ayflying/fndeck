package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"

	dpv1 "github.com/ayflying/fndeck/server/api/datapool/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	svcDataPool "github.com/ayflying/fndeck/server/internal/service/datapool"
	"github.com/ayflying/fndeck/server/internal/service/pgschema"
)

// ValidateDataNodeMigrationPair 校验数据节点级平滑迁移的源/目标节点合法性。
// 支持同数据池内跨集群升级（如 PG 16 -> PG 19、Redis 7 -> Redis 8），也支持跨同引擎数据池迁移。
func ValidateDataNodeMigrationPair(src, dst *entity.DataNodes) error {
	if src == nil {
		return gerror.NewCode(gcode.CodeNotFound, "源数据节点/集群不存在")
	}
	if dst == nil {
		return gerror.NewCode(gcode.CodeNotFound, "目标数据节点/集群不存在")
	}
	if src.Id == dst.Id {
		return gerror.NewCode(gcode.CodeBusinessValidationFailed, "目标数据集群与源数据集群相同，无需迁移")
	}
	if src.EngineType != dst.EngineType {
		return gerror.NewCodef(gcode.CodeBusinessValidationFailed, "无法跨引擎迁移：源为 %s，目标为 %s", src.EngineType, dst.EngineType)
	}
	if dst.Status != consts.NodeStatusOnline {
		return gerror.NewCodef(gcode.CodeBusinessValidationFailed, "目标数据集群 %s 当前状态为 %s，仅允许迁移至在线（online）集群", dst.Name, dst.Status)
	}
	return nil
}

// StartDataNodeAppsMigration 将指定 PG / Redis 数据节点下绑定的全部（或指定）应用平滑迁移至同引擎目标集群：
//  1. 预检源/目标节点连通性与底层实例差异（防止误把同库迁向自身导致清理源数据时丢数据）；
//  2. 默认自动将源节点置为 draining（排空），立刻阻断新应用落入旧集群；
//  3. 复用与跨计算池完全一致的 app_migrations 状态机、PG 跨版本 Schema 搬迁/逐表行数校验、Redis KV 搬迁与失败自动回退机制；
//  4. 后台串行依次执行各应用迁移，避免多应用并发搬迁对源/目标库造成突发抖动，且算力容器不跨节点搬家。
func (s *Service) StartDataNodeAppsMigration(ctx context.Context, req *dpv1.MigrateNodeAppsReq) (*dpv1.MigrateNodeAppsRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !authUser.IsSuperAdmin() || !authUser.HasScope(consts.ScopeAdminWrite) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可执行数据集群应用平滑迁移")
	}

	var srcNode, dstNode *entity.DataNodes
	if err = dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: req.Id}).Scan(&srcNode); err != nil {
		return nil, gerror.Wrap(err, "查询源数据集群失败")
	}
	if err = dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: req.TargetNodeId}).Scan(&dstNode); err != nil {
		return nil, gerror.Wrap(err, "查询目标数据集群失败")
	}
	if err = ValidateDataNodeMigrationPair(srcNode, dstNode); err != nil {
		return nil, err
	}

	// 实时探测源与目标集群连通性，任一不可达时立即拒绝，不修改任何状态
	srcProbe, err := s.dataPoolSvc.TestNode(ctx, &dpv1.TestNodeReq{NodeId: srcNode.Id})
	if err != nil || srcProbe == nil || !srcProbe.Ok {
		detail := ""
		if err != nil {
			detail = err.Error()
		} else if srcProbe != nil {
			detail = srcProbe.Message
		}
		return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "源数据集群 %s 当前不可达，无法执行数据搬迁：%s", srcNode.Name, detail)
	}
	dstProbe, err := s.dataPoolSvc.TestNode(ctx, &dpv1.TestNodeReq{NodeId: dstNode.Id})
	if err != nil || dstProbe == nil || !dstProbe.Ok {
		detail := ""
		if err != nil {
			detail = err.Error()
		} else if dstProbe != nil {
			detail = dstProbe.Message
		}
		return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "目标数据集群 %s 当前不可达，请先确认新集群运行正常：%s", dstNode.Name, detail)
	}

	// 防呆：严禁源与目标指向同一个底层数据库实例（否则切流后清理阶段会删掉刚刚切流的数据）
	if srcNode.EngineType == consts.DataEnginePG {
		srcDSN, _, okSrc := svcDataPool.ResolvePGNodeDSNs(ctx, srcNode.Id)
		dstDSN, _, okDst := svcDataPool.ResolvePGNodeDSNs(ctx, dstNode.Id)
		if !okSrc || !okDst {
			return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "无法解析源或目标 PostgreSQL 集群连接串")
		}
		if pgschema.HostAndDBOfDSN(srcDSN) == pgschema.HostAndDBOfDSN(dstDSN) {
			return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "源与目标 PostgreSQL 集群指向同一底层数据库实例，禁止迁移以免误清理数据")
		}
	} else {
		if strings.TrimSpace(srcNode.EndpointPreview) != "" &&
			strings.EqualFold(strings.TrimSpace(srcNode.EndpointPreview), strings.TrimSpace(dstNode.EndpointPreview)) {
			return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "源与目标 Redis 集群地址完全相同，无需迁移")
		}
	}

	// 在置为 draining 前先判定源 Redis 是否为当前默认路由节点，防止存量 redis_node_id=0 的应用被遗漏迁移
	isDefaultRedisNode := srcNode.EngineType == consts.DataEngineRedis && svcDataPool.ResolveDefaultRedisNodeID(ctx) == srcNode.Id

	// 默认自动将源集群切换为 draining（排空），确保迁移期间新创建应用全部自动分配至新集群
	drainSource := true
	if req.DrainSource != nil {
		drainSource = *req.DrainSource
	}
	drained := srcNode.Status == consts.NodeStatusDraining
	if drainSource && srcNode.Status != consts.NodeStatusDraining {
		if _, err = dao.DataNodes.Ctx(ctx).
			Where(do.DataNodes{Id: srcNode.Id}).
			Data(do.DataNodes{Status: consts.NodeStatusDraining}).
			Update(); err != nil {
			return nil, gerror.Wrap(err, "将源数据集群置为排空状态失败")
		}
		svcDataPool.InvalidateCache(srcNode.Id)
		clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(srcNode.Id, 10))
		drained = true
	}

	// 查询绑定在源集群上的待迁移应用
	var boundApps []*entity.Apps
	q := dao.Apps.Ctx(ctx).OrderAsc(dao.Apps.Columns().Id)
	if srcNode.EngineType == consts.DataEnginePG {
		q = q.Where(do.Apps{EnablePostgres: true, PgNodeId: srcNode.Id})
	} else if isDefaultRedisNode {
		q = q.WhereIn(dao.Apps.Columns().RedisNodeId, []int64{srcNode.Id, 0})
	} else {
		q = q.Where(do.Apps{RedisNodeId: srcNode.Id})
	}
	if len(req.AppIds) > 0 {
		q = q.WhereIn(dao.Apps.Columns().Id, req.AppIds)
	}
	if err = q.Scan(&boundApps); err != nil {
		return nil, gerror.Wrap(err, "查询源数据集群绑定应用失败")
	}

	res := &dpv1.MigrateNodeAppsRes{
		SourceNodeId:   srcNode.Id,
		TargetNodeId:   dstNode.Id,
		SourceNodeName: srcNode.Name,
		TargetNodeName: dstNode.Name,
		Drained:        drained,
		Started:        make([]dpv1.DataNodeAppMigrationItem, 0, len(boundApps)),
		Skipped:        make([]dpv1.DataNodeAppMigrationSkipped, 0),
	}

	if len(boundApps) == 0 {
		if drained {
			res.Message = fmt.Sprintf("源集群 %s 已设为排空（draining），当前无待迁移绑定应用，可直接安全停机下线", srcNode.Name)
		} else {
			res.Message = fmt.Sprintf("源集群 %s 当前无匹配的待迁移应用", srcNode.Name)
		}
		return res, nil
	}

	wsSlugMap, poolSlugMap := loadWorkspaceAndPoolSlugs(ctx, boundApps)
	startedIDs := make([]int64, 0, len(boundApps))

	for _, appRec := range boundApps {
		wsSlug := wsSlugMap[appRec.WorkspaceId]
		poolSlug := poolSlugMap[appRec.PoolId]

		sourceStatus := appRec.Status
		if sourceStatus == "" || sourceStatus == consts.AppStatusMigrating {
			if appRec.ActiveReleaseId > 0 {
				sourceStatus = consts.AppStatusSleeping
			} else {
				sourceStatus = consts.AppStatusCreated
			}
		}

		// 原子抢占应用状态为 migrating，跳过正在迁移中的应用
		updRes, uErr := dao.Apps.Ctx(ctx).
			Where(do.Apps{Id: appRec.Id}).
			WhereNot(dao.Apps.Columns().Status, consts.AppStatusMigrating).
			Data(do.Apps{Status: consts.AppStatusMigrating}).
			Update()
		if uErr != nil {
			res.Skipped = append(res.Skipped, dpv1.DataNodeAppMigrationSkipped{
				AppId:         appRec.Id,
				WorkspaceSlug: wsSlug,
				AppSlug:       appRec.Slug,
				Reason:        "锁定应用状态失败：" + uErr.Error(),
			})
			continue
		}
		if affected, _ := updRes.RowsAffected(); affected == 0 {
			res.Skipped = append(res.Skipped, dpv1.DataNodeAppMigrationSkipped{
				AppId:         appRec.Id,
				WorkspaceSlug: wsSlug,
				AppSlug:       appRec.Slug,
				Reason:        "该应用当前已有运行中的迁移任务，已跳过",
			})
			continue
		}

		migratePG := srcNode.EngineType == consts.DataEnginePG
		migrateRedis := srcNode.EngineType == consts.DataEngineRedis

		srcPGID, dstPGID := appRec.PgNodeId, appRec.PgNodeId
		srcRedisID, dstRedisID := appRec.RedisNodeId, appRec.RedisNodeId
		if migratePG {
			srcPGID = srcNode.Id
			dstPGID = dstNode.Id
		}
		if migrateRedis {
			srcRedisID = srcNode.Id
			dstRedisID = dstNode.Id
		}

		initLog := formatMigLog(fmt.Sprintf(
			"数据集群平滑迁移已入队：%s(#%d) -> %s(#%d)（引擎=%s，计算池保持 %s 不变）",
			srcNode.Name, srcNode.Id, dstNode.Name, dstNode.Id, strings.ToUpper(srcNode.EngineType), poolSlug,
		))

		migID, insErr := dao.AppMigrations.Ctx(ctx).Data(do.AppMigrations{
			AppId:                 appRec.Id,
			WorkspaceId:           appRec.WorkspaceId,
			OperatorUserId:        authUser.UserId,
			SourcePoolId:          appRec.PoolId,
			TargetPoolId:          appRec.PoolId,
			SourcePoolSlug:        poolSlug,
			TargetPoolSlug:        poolSlug,
			SourceNodeId:          appRec.AssignedNodeId,
			TargetNodeId:          appRec.AssignedNodeId,
			SourcePgNodeId:        srcPGID,
			TargetPgNodeId:        dstPGID,
			SourceRedisNodeId:     srcRedisID,
			TargetRedisNodeId:     dstRedisID,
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
		if insErr != nil {
			_, _ = dao.Apps.Ctx(ctx).Where(do.Apps{Id: appRec.Id}).Data(do.Apps{Status: sourceStatus}).Update()
			res.Skipped = append(res.Skipped, dpv1.DataNodeAppMigrationSkipped{
				AppId:         appRec.Id,
				WorkspaceSlug: wsSlug,
				AppSlug:       appRec.Slug,
				Reason:        "创建迁移任务失败：" + insErr.Error(),
			})
			continue
		}

		var migRec *entity.AppMigrations
		_ = dao.AppMigrations.Ctx(ctx).Where(do.AppMigrations{Id: migID}).Scan(&migRec)
		res.Started = append(res.Started, toDataNodeAppMigrationItem(migRec, wsSlug, appRec.Slug))
		startedIDs = append(startedIDs, migID)
	}

	audit.Record(ctx, "datapool.node.migrate_apps", "data_node", fmt.Sprintf("%s(#%d)->%s(#%d)", srcNode.Name, srcNode.Id, dstNode.Name, dstNode.Id), map[string]any{
		"source_node_id": srcNode.Id,
		"target_node_id": dstNode.Id,
		"engine_type":    srcNode.EngineType,
		"drained":        drained,
		"started_count":  len(startedIDs),
		"skipped_count":  len(res.Skipped),
	})

	// 后台按序串行推进本批迁移任务：每个应用仅在轮到自己搬迁时短暂开启数据冻结窗口，防止并发压垮数据库
	if len(startedIDs) > 0 {
		go func(ids []int64) {
			for _, id := range ids {
				s.executeMigrationAsync(id)
			}
		}(startedIDs)
	}

	res.Message = fmt.Sprintf(
		"已启动 %d 个应用的平滑迁移任务（跳过 %d 个）：%s -> %s",
		len(res.Started), len(res.Skipped), srcNode.Name, dstNode.Name,
	)
	return res, nil
}

// ListDataNodeMigrations 查询指定数据集群近期作为源或目标的应用平滑迁移任务，供前端实时轮询进度。
func (s *Service) ListDataNodeMigrations(ctx context.Context, req *dpv1.ListNodeMigrationsReq) (*dpv1.ListNodeMigrationsRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !authUser.IsSuperAdmin() {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可查看数据集群迁移记录")
	}

	limit := req.Limit
	if limit <= 0 || limit > 100 {
		limit = 30
	}

	var list []*entity.AppMigrations
	cols := dao.AppMigrations.Columns()
	if err = dao.AppMigrations.Ctx(ctx).
		Where(
			fmt.Sprintf("(%s = ? OR %s = ? OR %s = ? OR %s = ?)", cols.SourcePgNodeId, cols.TargetPgNodeId, cols.SourceRedisNodeId, cols.TargetRedisNodeId),
			req.Id, req.Id, req.Id, req.Id,
		).
		OrderDesc(cols.Id).
		Limit(limit).
		Scan(&list); err != nil {
		return nil, gerror.Wrap(err, "查询数据集群迁移记录失败")
	}

	appIDs := make([]int64, 0, len(list))
	wsIDs := make([]int64, 0, len(list))
	for _, m := range list {
		appIDs = append(appIDs, m.AppId)
		wsIDs = append(wsIDs, m.WorkspaceId)
	}
	appSlugMap := make(map[int64]string)
	wsSlugMap := make(map[int64]string)
	if len(appIDs) > 0 {
		var apps []*entity.Apps
		_ = dao.Apps.Ctx(ctx).WhereIn(dao.Apps.Columns().Id, appIDs).Scan(&apps)
		for _, a := range apps {
			appSlugMap[a.Id] = a.Slug
		}
	}
	if len(wsIDs) > 0 {
		var wss []*entity.Workspaces
		_ = dao.Workspaces.Ctx(ctx).WhereIn(dao.Workspaces.Columns().Id, wsIDs).Scan(&wss)
		for _, w := range wss {
			wsSlugMap[w.Id] = w.Slug
		}
	}

	items := make([]dpv1.DataNodeAppMigrationItem, 0, len(list))
	runningCount := 0
	for _, m := range list {
		if m.Status == consts.MigrationStatusRunning {
			runningCount++
		}
		items = append(items, toDataNodeAppMigrationItem(m, wsSlugMap[m.WorkspaceId], appSlugMap[m.AppId]))
	}
	return &dpv1.ListNodeMigrationsRes{
		Items:        items,
		RunningCount: runningCount,
	}, nil
}

// shouldRefreshDirectEnvOnDataMigration 判定同计算池数据迁移时是否必须向承载节点下发 ApplyRelease 刷新 DATABASE_URL 与出网放行规则。
// 无论应用处于运行态还是休眠冷备态，只要开启了 PG 直连且存在已发布版本就必须刷新，防止冷备容器残留旧 PG 连接串。
func shouldRefreshDirectEnvOnDataMigration(migratePG bool, activeReleaseID int64, pgDirectAllowed bool) bool {
	return migratePG && activeReleaseID > 0 && pgDirectAllowed
}

// collectOnlineDeploymentNodesForDataRefresh 收集应用当前部署或托管的全部在线算力节点（支持跨机多实例与同池冷备容器），
// 用于同计算池 PG 切换时就地刷新全部容器的 DATABASE_URL 与出网放行规则。
func (s *Service) collectOnlineDeploymentNodesForDataRefresh(ctx context.Context, appRec *entity.Apps, fallbackNode *entity.Nodes) []*entity.Nodes {
	seen := make(map[int64]bool)
	out := make([]*entity.Nodes, 0, 2)
	appendIfOnline := func(n *entity.Nodes) {
		if n == nil || seen[n.Id] || !s.hub.IsOnline(n.NodeUid) {
			return
		}
		seen[n.Id] = true
		out = append(out, n)
	}

	var deps []*entity.AppDeployments
	_ = dao.AppDeployments.Ctx(ctx).Where(do.AppDeployments{AppId: appRec.Id}).Scan(&deps)
	for _, d := range deps {
		if d.NodeId > 0 {
			appendIfOnline(s.getNodeByID(ctx, d.NodeId))
		}
	}
	if appRec.AssignedNodeId > 0 {
		appendIfOnline(s.getNodeByID(ctx, appRec.AssignedNodeId))
	}
	if appRec.PoolId > 0 {
		var poolNodes []*entity.Nodes
		_ = dao.Nodes.Ctx(ctx).Where(do.Nodes{PoolId: appRec.PoolId}).Scan(&poolNodes)
		for _, pn := range poolNodes {
			if pn != nil && s.hub.IsOnline(pn.NodeUid) && s.hub.IsAppHostedOnNode(pn.NodeUid, appRec.Id) {
				appendIfOnline(pn)
			}
		}
	}
	if len(out) == 0 && fallbackNode != nil {
		appendIfOnline(fallbackNode)
	}
	return out
}

func loadWorkspaceAndPoolSlugs(ctx context.Context, apps []*entity.Apps) (map[int64]string, map[int64]string) {
	wsMap := make(map[int64]string)
	poolMap := make(map[int64]string)
	wsIDs := make([]int64, 0, len(apps))
	poolIDs := make([]int64, 0, len(apps))
	for _, a := range apps {
		if a.WorkspaceId > 0 {
			wsIDs = append(wsIDs, a.WorkspaceId)
		}
		if a.PoolId > 0 {
			poolIDs = append(poolIDs, a.PoolId)
		}
	}
	if len(wsIDs) > 0 {
		var wss []*entity.Workspaces
		_ = dao.Workspaces.Ctx(ctx).WhereIn(dao.Workspaces.Columns().Id, wsIDs).Scan(&wss)
		for _, w := range wss {
			wsMap[w.Id] = w.Slug
		}
	}
	if len(poolIDs) > 0 {
		var pools []*entity.NodePools
		_ = dao.NodePools.Ctx(ctx).WhereIn(dao.NodePools.Columns().Id, poolIDs).Scan(&pools)
		for _, p := range pools {
			poolMap[p.Id] = p.Slug
		}
	}
	return wsMap, poolMap
}

func toDataNodeAppMigrationItem(m *entity.AppMigrations, wsSlug, appSlug string) dpv1.DataNodeAppMigrationItem {
	if m == nil {
		return dpv1.DataNodeAppMigrationItem{}
	}
	started, finished := "", ""
	if m.StartedAt != nil && !m.StartedAt.IsZero() {
		started = m.StartedAt.Time.Format(time.RFC3339)
	}
	if m.FinishedAt != nil && !m.FinishedAt.IsZero() {
		finished = m.FinishedAt.Time.Format(time.RFC3339)
	}
	return dpv1.DataNodeAppMigrationItem{
		Id:                m.Id,
		AppId:             m.AppId,
		WorkspaceSlug:     wsSlug,
		AppSlug:           appSlug,
		SourcePgNodeId:    m.SourcePgNodeId,
		TargetPgNodeId:    m.TargetPgNodeId,
		SourceRedisNodeId: m.SourceRedisNodeId,
		TargetRedisNodeId: m.TargetRedisNodeId,
		MigratePg:         m.MigratePg,
		MigrateRedis:      m.MigrateRedis,
		Status:            m.Status,
		Stage:             m.Stage,
		Progress:          m.Progress,
		RetryCount:        m.RetryCount,
		MaxRetries:        m.MaxRetries,
		ErrorMessage:      m.ErrorMessage,
		LogsText:          m.LogsText,
		StartedAt:         started,
		FinishedAt:        finished,
	}
}
