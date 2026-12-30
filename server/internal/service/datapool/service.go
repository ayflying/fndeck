package datapool

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/errfmt"
	"github.com/ayflying/fndeck/server/internal/service/workspace"
)

// Service 提供 PG / Redis 数据池与数据节点的生命周期管理及应用调度选址。
type Service struct {
	wsSvc *workspace.Service
}

// New 创建数据池管理服务实例。
func New() *Service {
	return &Service{wsSvc: workspace.New()}
}

// CanAccessDataPool 校验指定账号与工作空间是否有权使用该数据池。
func CanAccessDataPool(authUser *bizctx.AuthUser, pool *entity.DataPools, workspaceID int64) bool {
	if authUser == nil || pool == nil {
		return false
	}
	if authUser.IsSuperAdmin() {
		return true
	}
	switch pool.Visibility {
	case consts.PoolVisibilityPublic:
		return true
	case consts.PoolVisibilityWhitelist:
		if workspaceID <= 0 {
			return false
		}
		var allowed []int64
		_ = json.Unmarshal([]byte(pool.AllowedWorkspaces), &allowed)
		for _, id := range allowed {
			if id == workspaceID {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// List 返回数据池与数据节点列表（仅平台超级管理员可见）。
func (s *Service) List(ctx context.Context, req *v1.ListReq) (*v1.ListRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !authUser.IsSuperAdmin() {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可查看数据池与数据节点")
	}
	if !authUser.HasScope(consts.ScopeNodesRead) && !authUser.HasScope(consts.ScopeAppsRead) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前令牌缺少查看数据池权限")
	}

	var filterWsID int64
	if wsSlug := strings.TrimSpace(req.WorkspaceSlug); wsSlug != "" {
		ws, _, wsErr := s.wsSvc.RequireWorkspaceRole(ctx, wsSlug, consts.WorkspaceRoleViewer, "")
		if wsErr != nil {
			return nil, wsErr
		}
		filterWsID = ws.Id
	}

	poolCond := do.DataPools{}
	if eng := strings.TrimSpace(req.EngineType); eng != "" {
		poolCond.EngineType = eng
	}
	var allPools []*entity.DataPools
	if err = dao.DataPools.Ctx(ctx).Where(poolCond).OrderAsc(dao.DataPools.Columns().Id).Scan(&allPools); err != nil {
		return nil, gerror.Wrap(err, "查询数据池列表失败")
	}

	visiblePools := make([]v1.DataPoolItem, 0, len(allPools))
	poolSlugMap := make(map[int64]string)
	poolIdxMap := make(map[int64]int)
	for _, p := range allPools {
		if !CanAccessDataPool(authUser, p, filterWsID) {
			continue
		}
		var allowed []int64
		_ = json.Unmarshal([]byte(p.AllowedWorkspaces), &allowed)
		if allowed == nil {
			allowed = []int64{}
		}
		poolIdxMap[p.Id] = len(visiblePools)
		poolSlugMap[p.Id] = p.Slug
		visiblePools = append(visiblePools, v1.DataPoolItem{
			Id:                p.Id,
			Slug:              p.Slug,
			Name:              p.Name,
			EngineType:        p.EngineType,
			Visibility:        p.Visibility,
			AllowedWorkspaces: allowed,
			IsDefault:         p.IsDefault,
			Note:              p.Note,
		})
	}

	nodeCond := do.DataNodes{}
	if eng := strings.TrimSpace(req.EngineType); eng != "" {
		nodeCond.EngineType = eng
	}
	var allNodes []*entity.DataNodes
	if err = dao.DataNodes.Ctx(ctx).Where(nodeCond).OrderAsc(dao.DataNodes.Columns().Id).Scan(&allNodes); err != nil {
		return nil, gerror.Wrap(err, "查询数据节点列表失败")
	}

	pgBound, redisBound := countBoundAppsByDataNode(ctx)
	// 对存量尚未缓存 engine_version 的在线数据节点做一次有界并发轻量探测并落库，确保列表页首屏即显真实数据库版本
	backfillMissingDataNodeVersions(ctx, allNodes, poolIdxMap)

	nodeItems := make([]v1.DataNodeItem, 0, len(allNodes))
	for _, n := range allNodes {
		idx, ok := poolIdxMap[n.PoolId]
		if !ok {
			continue
		}
		bound := pgBound[n.Id]
		if n.EngineType == consts.DataEngineRedis {
			bound = redisBound[n.Id]
		}
		visiblePools[idx].TotalNodes++
		if n.Status == consts.NodeStatusOnline {
			visiblePools[idx].OnlineNodes++
		}
		visiblePools[idx].BoundApps += bound
		nodeItems = append(nodeItems, toDataNodeItem(n, poolSlugMap[n.PoolId], bound))
	}

	return &v1.ListRes{
		Pools: visiblePools,
		Nodes: nodeItems,
	}, nil
}

// UpsertPool 创建或更新 PG / Redis 数据池（仅 super_admin）。
func (s *Service) UpsertPool(ctx context.Context, req *v1.UpsertPoolReq) (*v1.UpsertPoolRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}

	slug := strings.ToLower(strings.TrimSpace(req.Slug))
	name := strings.TrimSpace(req.Name)
	allowed := req.AllowedWorkspaces
	if allowed == nil {
		allowed = []int64{}
	}
	allowedRaw, _ := json.Marshal(allowed)

	var existing *entity.DataPools
	if err := dao.DataPools.Ctx(ctx).Where(do.DataPools{Slug: slug}).Scan(&existing); err != nil {
		return nil, gerror.Wrap(err, "查询数据池失败")
	}
	if existing != nil && existing.EngineType != req.EngineType {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "不允许修改已有数据池的引擎类型")
	}

	// 同引擎只保留 1 个平台默认数据池，设置新默认池时自动取消旧默认池标记
	if req.IsDefault {
		_, _ = dao.DataPools.Ctx(ctx).
			Where(do.DataPools{EngineType: req.EngineType, IsDefault: true}).
			Data(do.DataPools{IsDefault: false}).Update()
	}

	var poolID int64
	var err error
	if existing == nil {
		poolID, err = dao.DataPools.Ctx(ctx).Data(do.DataPools{
			Slug:              slug,
			Name:              name,
			EngineType:        req.EngineType,
			Visibility:        req.Visibility,
			AllowedWorkspaces: string(allowedRaw),
			IsDefault:         req.IsDefault,
			Note:              strings.TrimSpace(req.Note),
		}).InsertAndGetId()
	} else {
		poolID = existing.Id
		_, err = dao.DataPools.Ctx(ctx).
			Where(do.DataPools{Id: existing.Id}).
			Data(do.DataPools{
				Name:              name,
				Visibility:        req.Visibility,
				AllowedWorkspaces: string(allowedRaw),
				IsDefault:         req.IsDefault,
				Note:              strings.TrimSpace(req.Note),
			}).Update()
	}
	if err != nil {
		return nil, gerror.Wrap(err, "保存数据池失败")
	}

	InvalidateCache(0)
	clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, "0")
	audit.Record(ctx, "datapool.upsert", "data_pool", slug, map[string]any{
		"engine_type": req.EngineType,
		"visibility":  req.Visibility,
		"is_default":  req.IsDefault,
	})

	return &v1.UpsertPoolRes{
		Pool: v1.DataPoolItem{
			Id:                poolID,
			Slug:              slug,
			Name:              name,
			EngineType:        req.EngineType,
			Visibility:        req.Visibility,
			AllowedWorkspaces: allowed,
			IsDefault:         req.IsDefault,
			Note:              strings.TrimSpace(req.Note),
		},
	}, nil
}

// DeletePool 删除空闲数据池（仅 super_admin，池下仍有节点时拒绝）。
func (s *Service) DeletePool(ctx context.Context, poolID int64) error {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return err
	}
	var target *entity.DataPools
	if err := dao.DataPools.Ctx(ctx).Where(do.DataPools{Id: poolID}).Scan(&target); err != nil || target == nil {
		return gerror.NewCode(gcode.CodeNotFound, "目标数据池不存在")
	}
	cnt, err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{PoolId: poolID}).Count()
	if err != nil {
		return gerror.Wrap(err, "校验数据池下属节点失败")
	}
	if cnt > 0 {
		return gerror.NewCodef(gcode.CodeBusinessValidationFailed, "该数据池下仍有 %d 个数据节点，请先移除节点后再删除数据池", cnt)
	}
	if _, err = dao.DataPools.Ctx(ctx).Where(do.DataPools{Id: poolID}).Delete(); err != nil {
		return gerror.Wrap(err, "删除数据池失败")
	}
	// 清理计算池对该已删数据池的默认关联
	if target.EngineType == consts.DataEnginePG {
		_, _ = dao.NodePools.Ctx(ctx).Where(do.NodePools{DefaultPgPoolId: poolID}).Data(do.NodePools{DefaultPgPoolId: 0}).Update()
	} else {
		_, _ = dao.NodePools.Ctx(ctx).Where(do.NodePools{DefaultRedisPoolId: poolID}).Data(do.NodePools{DefaultRedisPoolId: 0}).Update()
	}
	InvalidateCache(0)
	clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, "0")
	audit.Record(ctx, "datapool.delete", "data_pool", target.Slug, map[string]any{"pool_id": poolID})
	return nil
}

// CreateNode 纳管新的 PG 或 Redis 数据节点（保存前自动加密连接串并执行一次连通性探测）。
func (s *Service) CreateNode(ctx context.Context, req *v1.CreateNodeReq) (*v1.CreateNodeRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	var pool *entity.DataPools
	if err := dao.DataPools.Ctx(ctx).Where(do.DataPools{Slug: strings.TrimSpace(req.PoolSlug)}).Scan(&pool); err != nil || pool == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标数据池不存在")
	}

	dsn := strings.TrimSpace(req.Dsn)
	readDsn := strings.TrimSpace(req.ReadDsn)
	mode := normalizeDataMode(pool.EngineType, req.Mode, dsn, readDsn, req.MasterName)

	dsnCipher, err := crypto.EncryptSecret(dsn)
	if err != nil {
		return nil, gerror.Wrap(err, "加密主连接串失败")
	}
	readCipher := ""
	if readDsn != "" {
		if readCipher, err = crypto.EncryptSecret(readDsn); err != nil {
			return nil, gerror.Wrap(err, "加密只读副本连接串失败")
		}
	}

	extra := nodeExtra{MasterName: strings.TrimSpace(req.MasterName)}
	status := strings.TrimSpace(req.Status)
	lastErr := ""
	if _, _, detectedVer, memberVers, probeErr := ProbeConnectionWithVersion(ctx, pool.EngineType, mode, dsn, readDsn, req.MasterName); probeErr != nil {
		lastErr = truncateStr(probeErr.Error(), 240)
		if status == "" {
			status = consts.NodeStatusOffline
		}
	} else {
		if detectedVer != "" {
			extra.EngineVersion = detectedVer
		}
		if len(memberVers) > 0 {
			extra.MemberVersions = memberVers
		}
		if status == "" {
			status = consts.NodeStatusOnline
		}
	}
	extraBytes, _ := json.Marshal(extra)

	preview := MaskEndpointPreview(pool.EngineType, dsn)
	id, err := dao.DataNodes.Ctx(ctx).Data(do.DataNodes{
		PoolId:          pool.Id,
		Name:            strings.TrimSpace(req.Name),
		EngineType:      pool.EngineType,
		Mode:            mode,
		DsnCipher:       dsnCipher,
		ReadDsnCipher:   readCipher,
		ExtraJson:       string(extraBytes),
		EndpointPreview: preview,
		Status:          status,
		LastCheckAt:     gtime.Now(),
		LastError:       lastErr,
	}).InsertAndGetId()
	if err != nil {
		return nil, gerror.Wrap(err, "保存数据节点失败")
	}

	var created *entity.DataNodes
	_ = dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: id}).Scan(&created)

	InvalidateCache(id)
	clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(id, 10))
	audit.Record(ctx, "datanode.create", "data_node", created.Name, map[string]any{
		"node_id":     id,
		"pool_slug":   pool.Slug,
		"engine_type": pool.EngineType,
		"mode":        mode,
		"endpoint":    preview,
	})
	return &v1.CreateNodeRes{Node: toDataNodeItem(created, pool.Slug, 0)}, nil
}

// UpdateNode 更新数据节点名称、连接串、部署形态或状态。
func (s *Service) UpdateNode(ctx context.Context, req *v1.UpdateNodeReq) (*v1.UpdateNodeRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	var target *entity.DataNodes
	if err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: req.Id}).Scan(&target); err != nil || target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "数据节点不存在")
	}

	var targetPool *entity.DataPools
	if err := dao.DataPools.Ctx(ctx).Where(do.DataPools{Id: target.PoolId}).Scan(&targetPool); err != nil || targetPool == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "当前归属数据池不存在")
	}
	if reqSlug := strings.TrimSpace(req.PoolSlug); reqSlug != "" && reqSlug != targetPool.Slug {
		var nextPool *entity.DataPools
		if err := dao.DataPools.Ctx(ctx).Where(do.DataPools{Slug: reqSlug}).Scan(&nextPool); err != nil || nextPool == nil {
			return nil, gerror.NewCode(gcode.CodeNotFound, "目标数据池不存在")
		}
		if nextPool.EngineType != target.EngineType {
			return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "不能将数据节点切换至不同引擎类型的数据池")
		}
		targetPool = nextPool
	}

	updateData := do.DataNodes{
		PoolId: targetPool.Id,
		Name:   strings.TrimSpace(req.Name),
	}
	if req.Status != "" {
		updateData.Status = req.Status
	}

	effectiveDSN, _ := crypto.DecryptSecret(target.DsnCipher)
	if newDSN := strings.TrimSpace(req.Dsn); newDSN != "" {
		cipher, err := crypto.EncryptSecret(newDSN)
		if err != nil {
			return nil, gerror.Wrap(err, "加密主连接串失败")
		}
		effectiveDSN = newDSN
		updateData.DsnCipher = cipher
		updateData.EndpointPreview = MaskEndpointPreview(target.EngineType, newDSN)
	}

	effectiveRead, _ := crypto.DecryptSecret(target.ReadDsnCipher)
	if req.ClearRead {
		effectiveRead = ""
		updateData.ReadDsnCipher = ""
		// 清空 PG 只读从库后自动降回单机模式，避免列表继续显示「主从读写分离」
		if target.EngineType == consts.DataEnginePG {
			updateData.Mode = consts.DataModeStandalone
		}
	} else if newRead := strings.TrimSpace(req.ReadDsn); newRead != "" {
		cipher, err := crypto.EncryptSecret(newRead)
		if err != nil {
			return nil, gerror.Wrap(err, "加密只读副本连接串失败")
		}
		effectiveRead = newRead
		updateData.ReadDsnCipher = cipher
	}

	extra := parseNodeExtra(target.ExtraJson)
	if req.MasterName != "" || target.Mode == consts.DataModeSentinel {
		extra.MasterName = strings.TrimSpace(req.MasterName)
		eb, _ := json.Marshal(extra)
		updateData.ExtraJson = string(eb)
	}
	if req.Mode != "" && !(req.ClearRead && target.EngineType == consts.DataEnginePG) {
		updateData.Mode = normalizeDataMode(target.EngineType, req.Mode, effectiveDSN, effectiveRead, extra.MasterName)
	}

	if _, err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: target.Id}).Data(updateData).Update(); err != nil {
		return nil, gerror.Wrap(err, "更新数据节点失败")
	}

	InvalidateCache(target.Id)
	clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(target.Id, 10))

	var refreshed *entity.DataNodes
	_ = dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: target.Id}).Scan(&refreshed)
	pgBound, redisBound := countBoundAppsByDataNode(ctx)
	bound := pgBound[target.Id]
	if target.EngineType == consts.DataEngineRedis {
		bound = redisBound[target.Id]
	}

	audit.Record(ctx, "datanode.update", "data_node", refreshed.Name, map[string]any{
		"node_id":   target.Id,
		"pool_slug": targetPool.Slug,
		"status":    refreshed.Status,
	})
	return &v1.UpdateNodeRes{Node: toDataNodeItem(refreshed, targetPool.Slug, bound)}, nil
}

// DeleteNode 移除未绑定任何应用的数据节点（仅 super_admin）；
// 若为算力节点自动部署的托管节点，默认同步彻底删除宿主机上的容器（含哨兵容器）及数据卷，不留残留。
func (s *Service) DeleteNode(ctx context.Context, nodeID int64, keepContainer bool) error {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return err
	}
	var target *entity.DataNodes
	if err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: nodeID}).Scan(&target); err != nil || target == nil {
		return gerror.NewCode(gcode.CodeNotFound, "数据节点不存在")
	}
	var boundApps int
	var err error
	if target.EngineType == consts.DataEnginePG {
		boundApps, err = dao.Apps.Ctx(ctx).Where(do.Apps{PgNodeId: target.Id}).Count()
	} else {
		boundApps, err = dao.Apps.Ctx(ctx).Where(do.Apps{RedisNodeId: target.Id}).Count()
	}
	if err != nil {
		return gerror.Wrap(err, "校验数据节点绑定应用失败")
	}
	if boundApps > 0 {
		return gerror.NewCodef(gcode.CodeBusinessValidationFailed, "该数据节点仍绑定 %d 个应用，请先删除或迁移相关应用后再移除", boundApps)
	}
	extra := parseNodeExtra(target.ExtraJson)
	if !keepContainer && len(extra.ManagedMembers) > 0 {
		for _, m := range extra.ManagedMembers {
			if _, _, rmErr := cleanupManagedMemberContainersSafely(ctx, target.Id, m, true); rmErr != nil {
				return gerror.Wrapf(rmErr, "清理算力节点「%s」上的托管容器 %s 失败（若该算力节点已永久下线，可勾选「仅删平台记录」强制移除）",
					firstNonEmpty(m.AgentNodeName, m.AgentNodeUid), m.ContainerName)
			}
		}
	}
	if _, err = dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: target.Id}).Delete(); err != nil {
		return gerror.Wrap(err, "移除数据节点失败")
	}
	InvalidateCache(target.Id)
	clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(target.Id, 10))
	audit.Record(ctx, "datanode.delete", "data_node", target.Name, map[string]any{
		"node_id":        target.Id,
		"keep_container": keepContainer,
		"managed_count":  len(extra.ManagedMembers),
	})
	return nil
}

// TestNode 实时测试新建连接串或已有数据节点的连通性，并对已有节点自动刷新健康状态。
func (s *Service) TestNode(ctx context.Context, req *v1.TestNodeReq) (*v1.TestNodeRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}

	engineType := strings.TrimSpace(req.EngineType)
	mode := strings.TrimSpace(req.Mode)
	dsn := strings.TrimSpace(req.Dsn)
	readDsn := strings.TrimSpace(req.ReadDsn)
	masterName := strings.TrimSpace(req.MasterName)

	var existing *entity.DataNodes
	if req.NodeId > 0 {
		if err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: req.NodeId}).Scan(&existing); err != nil || existing == nil {
			return nil, gerror.NewCode(gcode.CodeNotFound, "待检测的数据节点不存在")
		}
		engineType = existing.EngineType
		if mode == "" {
			mode = existing.Mode
		}
		if dsn == "" {
			dsn, _ = crypto.DecryptSecret(existing.DsnCipher)
		}
		if readDsn == "" && existing.ReadDsnCipher != "" {
			readDsn, _ = crypto.DecryptSecret(existing.ReadDsnCipher)
		}
		if masterName == "" {
			masterName = parseNodeExtra(existing.ExtraJson).MasterName
		}
	}

	latencyMs, msg, detectedVer, memberVers, probeErr := ProbeConnectionWithVersion(ctx, engineType, mode, dsn, readDsn, masterName)
	if existing != nil {
		nextStatus := consts.NodeStatusOnline
		lastErr := ""
		if probeErr != nil {
			nextStatus = consts.NodeStatusOffline
			lastErr = truncateStr(errfmt.Friendly(probeErr), 240)
		} else {
			resetHealthFailCount(existing.Id)
		}
		if existing.Status == consts.NodeStatusDraining && probeErr == nil {
			nextStatus = consts.NodeStatusDraining
		}
		updateData := do.DataNodes{
			Status:      nextStatus,
			LastCheckAt: gtime.Now(),
			LastError:   lastErr,
		}
		if probeErr == nil {
			extra := parseNodeExtra(existing.ExtraJson)
			extraChanged := mergeDetectedVersions(&extra, detectedVer, memberVers)
			if !isActiveProvisionRunning(existing.Id) &&
				extra.ProvisionTask != nil &&
				extra.ProvisionTask.Status == "running" &&
				extra.ProvisionTask.Action != "provision_member" {
				if finalizeStuckProvisionTask(&extra, "手动探测通过，节点已上线", "手动连通性探测通过，自动收尾残留部署任务") {
					extraChanged = true
				}
			}
			if extraChanged {
				if rawExtra, mErr := json.Marshal(extra); mErr == nil {
					updateData.ExtraJson = string(rawExtra)
				}
			}
		}
		_, _ = dao.DataNodes.Ctx(ctx).
			Where(do.DataNodes{Id: existing.Id}).
			Data(updateData).Update()
		if existing.Status != nextStatus {
			InvalidateCache(existing.Id)
			clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(existing.Id, 10))
		}
	}

	if probeErr != nil {
		return &v1.TestNodeRes{
			Ok:        false,
			LatencyMs: latencyMs,
			Message:   errfmt.Friendly(probeErr),
		}, nil
	}
	return &v1.TestNodeRes{
		Ok:        true,
		LatencyMs: latencyMs,
		Message:   msg,
	}, nil
}

// SelectNodeForNewApp 按优先级（显式指定数据池 -> 计算池亲和默认池 -> 平台默认池）选出一个负载最轻的在线数据节点。
// 若平台未配置任何对应引擎的数据池且用户未显式指定池，返回 (nil, nil) 表示沿用主库/系统 Redis 兼容回落。
func (s *Service) SelectNodeForNewApp(ctx context.Context, authUser *bizctx.AuthUser, workspaceID int64, engineType, explicitPoolSlug string, preferredPoolID int64) (*entity.DataNodes, error) {
	var pool *entity.DataPools
	slug := strings.TrimSpace(explicitPoolSlug)
	if slug != "" {
		if err := dao.DataPools.Ctx(ctx).Where(do.DataPools{Slug: slug, EngineType: engineType}).Scan(&pool); err != nil {
			return nil, gerror.Wrap(err, "查询指定数据池失败")
		}
		if pool == nil {
			return nil, gerror.NewCodef(gcode.CodeNotFound, "指定的 %s 数据池 %q 不存在", strings.ToUpper(engineType), slug)
		}
		if !CanAccessDataPool(authUser, pool, workspaceID) {
			return nil, gerror.NewCodef(gcode.CodeNotAuthorized, "当前工作空间无权使用数据池 %q", slug)
		}
	} else if preferredPoolID > 0 {
		if err := dao.DataPools.Ctx(ctx).Where(do.DataPools{Id: preferredPoolID, EngineType: engineType}).Scan(&pool); err == nil && pool != nil {
			if !CanAccessDataPool(authUser, pool, workspaceID) {
				pool = nil
			}
		}
	}

	if pool == nil {
		var defPool *entity.DataPools
		if err := dao.DataPools.Ctx(ctx).Where(do.DataPools{EngineType: engineType, IsDefault: true}).Limit(1).Scan(&defPool); err == nil && defPool != nil {
			if CanAccessDataPool(authUser, defPool, workspaceID) {
				pool = defPool
			}
		}
	}
	if pool == nil {
		return nil, nil
	}

	var nodes []*entity.DataNodes
	if err := dao.DataNodes.Ctx(ctx).
		Where(do.DataNodes{PoolId: pool.Id, Status: consts.NodeStatusOnline}).
		OrderAsc(dao.DataNodes.Columns().Id).
		Scan(&nodes); err != nil {
		return nil, gerror.Wrap(err, "查询数据池在线节点失败")
	}
	if len(nodes) == 0 {
		if slug != "" {
			return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "数据池 %q 当前暂无在线数据节点", pool.Slug)
		}
		return nil, nil
	}
	if len(nodes) == 1 {
		return nodes[0], nil
	}

	pgBound, redisBound := countBoundAppsByDataNode(ctx)
	counts := pgBound
	if engineType == consts.DataEngineRedis {
		counts = redisBound
	}
	best := nodes[0]
	bestCnt := counts[best.Id]
	for _, n := range nodes[1:] {
		if c := counts[n.Id]; c < bestCnt {
			best = n
			bestCnt = c
		}
	}
	return best, nil
}

func requireSuperAdmin(ctx context.Context) (*bizctx.AuthUser, error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !u.IsSuperAdmin() || !u.HasScope(consts.ScopeAdminWrite) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可管理数据资源池")
	}
	return u, nil
}

func countBoundAppsByDataNode(ctx context.Context) (pgCounts map[int64]int, redisCounts map[int64]int) {
	pgCounts = make(map[int64]int)
	redisCounts = make(map[int64]int)
	var apps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).
		Fields(dao.Apps.Columns().PgNodeId, dao.Apps.Columns().RedisNodeId).
		Scan(&apps); err != nil {
		return
	}
	for _, a := range apps {
		if a.PgNodeId > 0 {
			pgCounts[a.PgNodeId]++
		}
		if a.RedisNodeId > 0 {
			redisCounts[a.RedisNodeId]++
		}
	}
	return
}

func normalizeDataMode(engineType, mode, dsn, readDsn, masterName string) string {
	m := strings.TrimSpace(mode)
	if m != "" {
		return m
	}
	if engineType == consts.DataEnginePG {
		if strings.TrimSpace(readDsn) != "" {
			return consts.DataModePrimaryReplica
		}
		return consts.DataModeStandalone
	}
	if strings.TrimSpace(masterName) != "" {
		return consts.DataModeSentinel
	}
	if strings.Contains(dsn, ",") {
		return consts.DataModeCluster
	}
	return consts.DataModeStandalone
}

func toDataNodeItem(n *entity.DataNodes, poolSlug string, boundApps int) v1.DataNodeItem {
	if n == nil {
		return v1.DataNodeItem{}
	}
	lastCheck := ""
	if n.LastCheckAt != nil && !n.LastCheckAt.IsZero() {
		lastCheck = n.LastCheckAt.Time.Format(time.RFC3339)
	}
	extra := parseNodeExtra(n.ExtraJson)
	plainDSN, _ := crypto.DecryptSecret(n.DsnCipher)
	readPlain := ""
	readPreview := ""
	if strings.TrimSpace(n.ReadDsnCipher) != "" {
		if dec, err := crypto.DecryptSecret(n.ReadDsnCipher); err == nil && strings.TrimSpace(dec) != "" {
			readPlain = dec
			readPreview = MaskEndpointPreview(n.EngineType, dec)
		}
	}
	managedList := extra.ManagedMembers
	if managedList == nil {
		managedList = []v1.ManagedMemberMeta{}
	}
	members := extractMemberSummaries(n, plainDSN, readPlain)
	for i := range members {
		if mm := findManagedMember(managedList, members[i].Addr); mm != nil {
			members[i].Managed = true
			members[i].AgentNodeName = mm.AgentNodeName
		}
		if ver := extra.MemberVersions[strings.ToLower(strings.TrimSpace(members[i].Addr))]; ver != "" {
			members[i].Version = ver
		} else if extra.EngineVersion != "" {
			members[i].Version = extra.EngineVersion
		}
	}
	members = appendPendingManagedMemberSummaries(n, members, managedList)
	return v1.DataNodeItem{
		Id:                  n.Id,
		PoolId:              n.PoolId,
		PoolSlug:            poolSlug,
		Name:                n.Name,
		EngineType:          n.EngineType,
		Mode:                n.Mode,
		Version:             extra.EngineVersion,
		EndpointPreview:     n.EndpointPreview,
		ReadEndpointPreview: readPreview,
		HasReadReplica:      strings.TrimSpace(n.ReadDsnCipher) != "",
		MasterName:          extra.MasterName,
		Status:              n.Status,
		BoundApps:           boundApps,
		LastCheckAt:         lastCheck,
		LastError:           n.LastError,
		Managed:             len(managedList) > 0,
		ManagedMembers:      managedList,
		Members:             members,
		ProvisionTask:       extra.ProvisionTask,
	}
}

func backfillMissingDataNodeVersions(ctx context.Context, nodes []*entity.DataNodes, visiblePoolIdx map[int64]int) {
	need := make([]*entity.DataNodes, 0)
	for _, n := range nodes {
		if _, ok := visiblePoolIdx[n.PoolId]; !ok {
			continue
		}
		if n.Status != consts.NodeStatusOnline && n.Status != consts.NodeStatusDraining {
			continue
		}
		if strings.TrimSpace(parseNodeExtra(n.ExtraJson).EngineVersion) == "" {
			need = append(need, n)
		}
	}
	if len(need) == 0 {
		return
	}
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for _, n := range need {
		wg.Add(1)
		go func(node *entity.DataNodes) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ver, memberVers := probeNodeVersionQuick(ctx, node)
			if ver == "" && len(memberVers) == 0 {
				return
			}
			extra := parseNodeExtra(node.ExtraJson)
			if ver != "" {
				extra.EngineVersion = ver
			}
			if len(memberVers) > 0 {
				if extra.MemberVersions == nil {
					extra.MemberVersions = make(map[string]string, len(memberVers))
				}
				for k, v := range memberVers {
					extra.MemberVersions[k] = v
				}
			}
			if raw, err := json.Marshal(extra); err == nil {
				node.ExtraJson = string(raw)
				_ = saveNodeExtra(ctx, node.Id, extra)
			}
		}(n)
	}
	wg.Wait()
}

func truncateStr(s string, maxLen int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxLen {
		return string(r)
	}
	return string(r[:maxLen])
}
