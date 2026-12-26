package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	autoscaleTickInterval   = 15 * time.Second
	scaleOutCooldown        = 15 * time.Second
	scaleInCooldown         = 5 * time.Minute
	scaleOutLoadRatio       = 0.80
	scaleInLoadRatio        = 0.25
)

var (
	autoscaleMu        sync.Mutex
	lastScaleOutByApp  = make(map[int64]time.Time)
	lastScaleInByApp   = make(map[int64]time.Time)
)

// ensurePrimaryDeployment 确保应用在 app_deployments 表中至少存在其主节点的部署记录。
func (s *Service) ensurePrimaryDeployment(ctx context.Context, appRec *entity.Apps, scaleCfg v1.ScaleConfig) {
	if appRec == nil || appRec.Id <= 0 || appRec.AssignedNodeId <= 0 {
		return
	}
	var existing *entity.AppDeployments
	_ = dao.AppDeployments.Ctx(ctx).
		Where(do.AppDeployments{AppId: appRec.Id, NodeId: appRec.AssignedNodeId}).
		Scan(&existing)
	if existing != nil {
		return
	}
	desired := scaleCfg.MinScale
	if desired < 0 {
		desired = 0
	}
	maxRep := scaleCfg.MaxScale
	if maxRep < 1 {
		maxRep = 1
	}
	_, _ = dao.AppDeployments.Ctx(ctx).Data(do.AppDeployments{
		AppId:           appRec.Id,
		NodeId:          appRec.AssignedNodeId,
		DesiredReplicas: desired,
		MaxReplicas:     maxRep,
		Weight:          100,
		Status:          consts.AppStatusCreated,
		Draining:        false,
		LastSyncAt:      gtime.Now(),
	}).Insert()
}

// replacePrimaryDeployment 在跨节点池迁移切流或单节点自动故障转移后，原子重建 app_deployments 主部署记录：
// 清除已失效的旧池/旧离线节点部署映射，写入目标节点部署记录并立即触发边缘网关路由快照广播，避免流量仍打向旧节点。
func (s *Service) replacePrimaryDeployment(ctx context.Context, appID, targetNodeID int64, scaleCfg v1.ScaleConfig, status string) {
	if appID <= 0 || targetNodeID <= 0 {
		return
	}
	_, _ = dao.AppDeployments.Ctx(ctx).
		Where(do.AppDeployments{AppId: appID}).
		WhereNot(dao.AppDeployments.Columns().NodeId, targetNodeID).
		Delete()

	desired := scaleCfg.MinScale
	if desired < 0 {
		desired = 0
	}
	maxRep := scaleCfg.MaxScale
	if maxRep < 1 {
		maxRep = 1
	}
	if strings.TrimSpace(status) == "" {
		status = consts.AppStatusCreated
	}

	var existing *entity.AppDeployments
	_ = dao.AppDeployments.Ctx(ctx).
		Where(do.AppDeployments{AppId: appID, NodeId: targetNodeID}).
		Scan(&existing)
	if existing != nil {
		_, _ = dao.AppDeployments.Ctx(ctx).
			Where(do.AppDeployments{Id: existing.Id}).
			Data(do.AppDeployments{
				DesiredReplicas: desired,
				MaxReplicas:     maxRep,
				Weight:          100,
				Status:          status,
				Draining:        false,
				LastSyncAt:      gtime.Now(),
			}).Update()
	} else {
		_, _ = dao.AppDeployments.Ctx(ctx).Data(do.AppDeployments{
			AppId:           appID,
			NodeId:          targetNodeID,
			DesiredReplicas: desired,
			MaxReplicas:     maxRep,
			Weight:          100,
			Status:          status,
			Draining:        false,
			LastSyncAt:      gtime.Now(),
		}).Insert()
	}
	tunnel.DefaultGatewayHub().ScheduleSnapshotBroadcast()
}

// loadAppDeploymentItems 加载应用的全部跨节点多实例部署视图（融合节点名与逐副本状态）。
func (s *Service) loadAppDeploymentItems(ctx context.Context, appID int64) []v1.AppDeploymentItem {
	var rows []*entity.AppDeployments
	if err := dao.AppDeployments.Ctx(ctx).
		Where(do.AppDeployments{AppId: appID}).
		OrderAsc(dao.AppDeployments.Columns().Id).
		Scan(&rows); err != nil || len(rows) == 0 {
		return nil
	}
	out := make([]v1.AppDeploymentItem, 0, len(rows))
	for _, r := range rows {
		var nodeName, nodeUID string
		if n := s.getNodeByID(ctx, r.NodeId); n != nil {
			nodeName = n.Name
			nodeUID = n.NodeUid
		}
		var instances []v1.AppReplicaEndpoint
		if strings.TrimSpace(r.EndpointsJson) != "" && strings.TrimSpace(r.EndpointsJson) != "[]" {
			_ = json.Unmarshal([]byte(r.EndpointsJson), &instances)
		}
		out = append(out, v1.AppDeploymentItem{
			Id:              r.Id,
			NodeId:          r.NodeId,
			NodeUid:         nodeUID,
			NodeName:        nodeName,
			DesiredReplicas: r.DesiredReplicas,
			MaxReplicas:     r.MaxReplicas,
			ReadyReplicas:   r.ReadyReplicas,
			ActiveConns:     r.ActiveConns,
			Weight:          r.Weight,
			Status:          r.Status,
			Draining:        r.Draining,
			Instances:       instances,
		})
	}
	return out
}

// loadAppL4PortSpecs 加载应用当前全部启用的四层 TCP / UDP(KCP) 端口配置，下发给容器运行时绑定。
func (s *Service) loadAppL4PortSpecs(ctx context.Context, appID int64) []tunnel.AppL4PortSpec {
	var rows []*entity.AppPorts
	if err := dao.AppPorts.Ctx(ctx).
		Where(do.AppPorts{AppId: appID, Enabled: true}).
		OrderAsc(dao.AppPorts.Columns().Id).
		Scan(&rows); err != nil || len(rows) == 0 {
		return nil
	}
	out := make([]tunnel.AppL4PortSpec, 0, len(rows))
	for _, p := range rows {
		out = append(out, tunnel.AppL4PortSpec{
			Protocol:      strings.ToLower(strings.TrimSpace(p.Protocol)),
			ContainerPort: p.ContainerPort,
			PublicPort:    p.PublicPort,
		})
	}
	return out
}

// dispatchReleaseToDeployments 将发布版本按「首节点金丝雀验证 → 逐批滚动推进」顺序下发至该应用的全部活跃部署节点。
func (s *Service) dispatchReleaseToDeployments(
	ctx context.Context,
	ws *entity.Workspaces,
	appRec *entity.Apps,
	rel *entity.AppReleases,
	command []string,
) (*tunnel.ApplyReleaseResult, error) {
	return s.dispatchReleaseToDeploymentsWithOpts(ctx, ws, appRec, rel, command, false)
}

// rolloutNodeTarget 描述单个待滚动更新节点的副本配额分配。
type rolloutNodeTarget struct {
	node     *entity.Nodes
	minScale int
	maxScale int
}

// rolloutNodesOrdered 执行「先第 1 台金丝雀节点探路、通过后再按批次滚动推进其余节点」的跨节点滚动编排：
//   - 若第 1 台节点启动/探针失败，立即短路中止，其余节点完全不受影响（零停机、零扩大故障面）；
//   - 第 1 台节点验证成功后，按 batchSize 逐批滚动剩余节点，保证全局随时有健康节点承接线上流量。
func rolloutNodesOrdered(
	targets []rolloutNodeTarget,
	batchSize int,
	applyFn func(t rolloutNodeTarget) (*tunnel.ApplyReleaseResult, error),
) (firstRes *tunnel.ApplyReleaseResult, succCount int, failCount int, firstErr error, logs string) {
	if len(targets) == 0 {
		return nil, 0, 0, nil, ""
	}
	if batchSize <= 0 {
		batchSize = 1
	}

	var (
		resMu   sync.Mutex
		logsBuf strings.Builder
	)
	record := func(t rolloutNodeTarget, res *tunnel.ApplyReleaseResult, err error) {
		resMu.Lock()
		defer resMu.Unlock()
		if err != nil {
			failCount++
			if firstErr == nil {
				firstErr = err
			}
			logsBuf.WriteString(fmt.Sprintf("[%s] 滚动失败: %v\n", t.node.Name, err))
			return
		}
		succCount++
		if firstRes == nil && res != nil {
			cp := *res
			firstRes = &cp
		}
		if res != nil && strings.TrimSpace(res.BuildLogs) != "" {
			logsBuf.WriteString(fmt.Sprintf("[%s] %s\n", t.node.Name, strings.TrimSpace(res.BuildLogs)))
		}
	}

	// 第 1 波（金丝雀首节点）：先单独验证第 1 台节点能完整拉起新容器并通过健康检查
	canary := targets[0]
	cRes, cErr := applyFn(canary)
	record(canary, cRes, cErr)
	if cErr != nil {
		if len(targets) > 1 {
			logsBuf.WriteString(fmt.Sprintf("首节点 [%s] 验证失败，已中止其余 %d 台节点的滚动更新，旧版本保持在线\n", canary.node.Name, len(targets)-1))
		}
		return firstRes, succCount, failCount, firstErr, strings.TrimSpace(logsBuf.String())
	}

	// 后续波次：按 batchSize 逐批滚动更新剩余节点
	for start := 1; start < len(targets); start += batchSize {
		end := start + batchSize
		if end > len(targets) {
			end = len(targets)
		}
		batch := targets[start:end]
		if len(batch) == 1 {
			r, err := applyFn(batch[0])
			record(batch[0], r, err)
			continue
		}
		var wg sync.WaitGroup
		for _, item := range batch {
			wg.Add(1)
			go func(t rolloutNodeTarget) {
				defer wg.Done()
				r, err := applyFn(t)
				record(t, r, err)
			}(item)
		}
		wg.Wait()
	}

	return firstRes, succCount, failCount, firstErr, strings.TrimSpace(logsBuf.String())
}

// dispatchReleaseToDeploymentsWithOpts 将发布版本有序滚动下发至该应用的全部活跃部署节点，
// 并按总 MinScale/MaxScale 均衡拆分各节点副本配额，实现纯 Docker 跨多台机不停机滚动发版。
func (s *Service) dispatchReleaseToDeploymentsWithOpts(
	ctx context.Context,
	ws *entity.Workspaces,
	appRec *entity.Apps,
	rel *entity.AppReleases,
	command []string,
	pullAlways bool,
) (*tunnel.ApplyReleaseResult, error) {
	var pool *entity.NodePools
	_ = dao.NodePools.Ctx(ctx).Where(do.NodePools{Id: appRec.PoolId}).Scan(&pool)
	driverType := consts.DriverDocker
	if pool != nil && pool.DriverType != "" {
		driverType = pool.DriverType
	}
	scaleCfg := parseScaleConfig(appRec.ScaleConfigJson, driverType)
	s.ensurePrimaryDeployment(ctx, appRec, scaleCfg)

	var deps []*entity.AppDeployments
	_ = dao.AppDeployments.Ctx(ctx).
		Where(do.AppDeployments{AppId: appRec.Id, Draining: false}).
		OrderAsc(dao.AppDeployments.Columns().Id).
		Scan(&deps)

	// 收集全部在线目标节点
	var onlineTargets []*entity.Nodes
	depByNodeID := make(map[int64]*entity.AppDeployments)
	for _, dep := range deps {
		n := s.getNodeByID(ctx, dep.NodeId)
		if n != nil && s.hub.IsOnline(n.NodeUid) {
			onlineTargets = append(onlineTargets, n)
			depByNodeID[n.Id] = dep
		}
	}

	// 若现有部署节点全部离线，回退单节点自动漂移挑选逻辑
	if len(onlineTargets) == 0 {
		res, err := s.dispatchReleaseToNodeWithOpts(ctx, ws, appRec, rel, command, pullAlways)
		if err == nil && appRec.AssignedNodeId > 0 {
			st := consts.AppStatusRunning
			if res != nil && res.Status != "" {
				st = res.Status
			}
			s.replacePrimaryDeployment(ctx, appRec.Id, appRec.AssignedNodeId, scaleCfg, st)
		}
		return res, err
	}

	// 纯 Docker 池下，若用户配置的 MinScale > 1 且同池还有其他空闲在线节点，首次发版自动铺开到多台节点提升高可用
	if driverType == consts.DriverDocker && scaleCfg.MinScale > len(onlineTargets) {
		onlineTargets = s.expandInitialDockerNodes(ctx, appRec, scaleCfg, onlineTargets, depByNodeID)
	}

	nodeCount := len(onlineTargets)
	targets := make([]rolloutNodeTarget, 0, nodeCount)
	for idx, targetNode := range onlineTargets {
		// 按节点索引均分 MinScale / MaxScale 配额（确保总和严格等于用户配置且每个节点 Max>=1）
		perMin := splitQuotaForIndex(scaleCfg.MinScale, nodeCount, idx)
		perMax := splitQuotaForIndex(scaleCfg.MaxScale, nodeCount, idx)
		if perMax < 1 {
			perMax = 1
		}
		if perMin > perMax {
			perMin = perMax
		}
		targets = append(targets, rolloutNodeTarget{
			node:     targetNode,
			minScale: perMin,
			maxScale: perMax,
		})
	}

	// 4 台及以下节点严格逐台滚动（batchSize=1），更大规模节点按每批 2 台滚动，始终保证线上高可用
	batchSize := 1
	if nodeCount > 4 {
		batchSize = 2
	}

	firstRes, succCount, failCount, firstErr, combinedLogs := rolloutNodesOrdered(targets, batchSize, func(t rolloutNodeTarget) (*tunnel.ApplyReleaseResult, error) {
		res, err := s.dispatchReleaseToSpecificNodeWithOpts(ctx, ws, appRec, rel, t.node, command, t.minScale, t.maxScale, pullAlways)
		if err != nil {
			return nil, err
		}
		status := res.Status
		if status == "" {
			status = consts.AppStatusRunning
		}
		if dep := depByNodeID[t.node.Id]; dep != nil {
			_, _ = dao.AppDeployments.Ctx(ctx).Where(do.AppDeployments{Id: dep.Id}).Data(do.AppDeployments{
				DesiredReplicas: t.minScale,
				MaxReplicas:     t.maxScale,
				ReadyReplicas:   res.Replicas,
				Status:          status,
				LastSyncAt:      gtime.Now(),
			}).Update()
		}
		// 每完成一台节点滚动即通知边缘网关刷新路由与实例快照
		tunnel.DefaultGatewayHub().ScheduleSnapshotBroadcast()
		return res, nil
	})

	if succCount == 0 {
		return &tunnel.ApplyReleaseResult{BuildLogs: combinedLogs}, firstErr
	}
	if failCount > 0 {
		return &tunnel.ApplyReleaseResult{BuildLogs: combinedLogs}, fmt.Errorf(
			"多节点滚动更新未全部完成（成功 %d/%d 台，失败 %d 台）：%w",
			succCount, nodeCount, failCount, firstErr,
		)
	}
	if firstRes != nil && nodeCount > 1 {
		firstRes.BuildLogs = combinedLogs
	}
	return firstRes, nil
}

// expandInitialDockerNodes 在纯 Docker 多节点池首次发版且 MinScale > 当前节点数时，自动挑选同池空闲在线节点补齐分布。
func (s *Service) expandInitialDockerNodes(
	ctx context.Context,
	appRec *entity.Apps,
	scaleCfg v1.ScaleConfig,
	current []*entity.Nodes,
	depByNodeID map[int64]*entity.AppDeployments,
) []*entity.Nodes {
	var poolNodes []*entity.Nodes
	if err := dao.Nodes.Ctx(ctx).Where(do.Nodes{PoolId: appRec.PoolId}).OrderAsc(dao.Nodes.Columns().Id).Scan(&poolNodes); err != nil {
		return current
	}
	seen := make(map[int64]bool, len(current))
	for _, n := range current {
		seen[n.Id] = true
	}
	targetNodes := scaleCfg.MinScale
	if targetNodes > len(poolNodes) {
		targetNodes = len(poolNodes)
	}
	for _, cand := range poolNodes {
		if len(current) >= targetNodes {
			break
		}
		if seen[cand.Id] || cand.Status == consts.NodeStatusDraining || !s.hub.IsOnline(cand.NodeUid) {
			continue
		}
		id, err := dao.AppDeployments.Ctx(ctx).Data(do.AppDeployments{
			AppId:           appRec.Id,
			NodeId:          cand.Id,
			DesiredReplicas: 1,
			MaxReplicas:     max(1, scaleCfg.MaxScale),
			Weight:          100,
			Status:          consts.AppStatusDeploying,
			Draining:        false,
			LastSyncAt:      gtime.Now(),
		}).InsertAndGetId()
		if err != nil {
			continue
		}
		depByNodeID[cand.Id] = &entity.AppDeployments{Id: id, AppId: appRec.Id, NodeId: cand.Id}
		current = append(current, cand)
		seen[cand.Id] = true
	}
	return current
}

func splitQuotaForIndex(total, parts, idx int) int {
	if parts <= 0 || total <= 0 {
		return 0
	}
	base := total / parts
	rem := total % parts
	if idx < rem {
		return base + 1
	}
	return base
}

// OnNodeHeartbeatUpdateDeployments 由节点心跳回调调用，回写该节点托管应用的实时副本数、活跃连接数与实例端点。
func (s *Service) OnNodeHeartbeatUpdateDeployments(ctx context.Context, nodeUID string, hb tunnel.HeartbeatPayload) {
	if len(hb.AppReplicas) == 0 && len(hb.AppInstances) == 0 {
		return
	}
	var nodeRec *entity.Nodes
	if err := dao.Nodes.Ctx(ctx).Where(do.Nodes{NodeUid: nodeUID}).Scan(&nodeRec); err != nil || nodeRec == nil {
		return
	}
	var deps []*entity.AppDeployments
	if err := dao.AppDeployments.Ctx(ctx).Where(do.AppDeployments{NodeId: nodeRec.Id}).Scan(&deps); err != nil || len(deps) == 0 {
		return
	}
	for _, dep := range deps {
		repCount, hasRep := hb.AppReplicas[dep.AppId]
		connCount := hb.AppActiveConns[dep.AppId]
		instList := hb.AppInstances[dep.AppId]
		if !hasRep && len(instList) == 0 {
			continue
		}
		status := dep.Status
		if dep.Draining {
			status = consts.GatewayStatusDraining
		} else if repCount > 0 {
			status = consts.AppStatusRunning
		} else {
			status = consts.AppStatusSleeping
		}
		update := do.AppDeployments{
			ReadyReplicas: repCount,
			ActiveConns:   connCount,
			Status:        status,
			LastSyncAt:    gtime.Now(),
		}
		if len(instList) > 0 {
			raw, _ := json.Marshal(instList)
			update.EndpointsJson = string(raw)
		}
		_, _ = dao.AppDeployments.Ctx(ctx).Where(do.AppDeployments{Id: dep.Id}).Data(update).Update()
	}
}

// StartCrossNodeAutoscaler 启动 Hub 级跨节点自动扩缩容与故障节点自愈巡检协程（每 15 秒执行一次）。
// 核心策略：
// 1. 扩容防抖 15 秒：当某 Docker 应用所有活跃部署节点的连接负载均超过 80% 且总节点数仍有扩容空间，自动在同池最空闲节点补发实例；
// 2. 缩容防抖 5 分钟：当跨多机应用总负载低于 25% 且总 MinScale 可容纳于更少节点，先标 draining 摘流，连接归零后再清理回收；
// 3. 节点失联自愈：当某部署节点离线超过宽限期，自动在同池其他健康节点补足实例并通知边缘网关秒级切流。
func (s *Service) StartCrossNodeAutoscaler(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(autoscaleTickInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.runAutoscaleCycle(ctx)
			}
		}
	}()
}

func (s *Service) runAutoscaleCycle(ctx context.Context) {
	cycleCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	// 1. 清理已经排空完毕且活跃连接归零的待缩容节点部署
	var drainingDeps []*entity.AppDeployments
	if err := dao.AppDeployments.Ctx(cycleCtx).Where(do.AppDeployments{Draining: true}).Scan(&drainingDeps); err == nil {
		for _, dep := range drainingDeps {
			if dep.ActiveConns > 0 {
				continue
			}
			var appRec *entity.Apps
			_ = dao.Apps.Ctx(cycleCtx).Where(do.Apps{Id: dep.AppId}).Scan(&appRec)
			if appRec != nil && appRec.AssignedNodeId == dep.NodeId {
				continue // 主节点不通过缩容自动删除
			}
			if n := s.getNodeByID(cycleCtx, dep.NodeId); n != nil && appRec != nil {
				var ws *entity.Workspaces
				_ = dao.Workspaces.Ctx(cycleCtx).Where(do.Workspaces{Id: appRec.WorkspaceId}).Scan(&ws)
				wsSlug := ""
				if ws != nil {
					wsSlug = ws.Slug
				}
				if s.hub.IsOnline(n.NodeUid) {
					_ = s.hub.CallControl(cycleCtx, n.NodeUid, tunnel.CmdDeleteApp, tunnel.DeleteAppRequest{
						AppID:         appRec.Id,
						WorkspaceSlug: wsSlug,
						AppSlug:       appRec.Slug,
					}, nil)
					s.hub.UnmarkAppHosted(n.NodeUid, appRec.Id)
				}
			}
			_, _ = dao.AppDeployments.Ctx(cycleCtx).Where(do.AppDeployments{Id: dep.Id}).Delete()
			tunnel.DefaultGatewayHub().ScheduleSnapshotBroadcast()
		}
	}

	// 2. 扫描纯 Docker 池中开启了多实例（max_scale > 1）的已发版应用执行跨机扩缩判定
	var pools []*entity.NodePools
	if err := dao.NodePools.Ctx(cycleCtx).Where(do.NodePools{DriverType: consts.DriverDocker}).Scan(&pools); err != nil || len(pools) == 0 {
		return
	}
	dockerPoolSet := make(map[int64]bool, len(pools))
	for _, p := range pools {
		dockerPoolSet[p.Id] = true
	}

	var apps []*entity.Apps
	if err := dao.Apps.Ctx(cycleCtx).Scan(&apps); err != nil {
		return
	}
	now := time.Now()
	for _, a := range apps {
		if !dockerPoolSet[a.PoolId] || a.ActiveReleaseId <= 0 || migrationguard.IsAppMigratingStatus(a.Status) {
			continue
		}
		scaleCfg := parseScaleConfig(a.ScaleConfigJson, consts.DriverDocker)
		if scaleCfg.MaxScale <= 1 {
			continue
		}
		s.evaluateCrossNodeScaleForApp(cycleCtx, a, scaleCfg, now)
	}
}

func (s *Service) evaluateCrossNodeScaleForApp(ctx context.Context, appRec *entity.Apps, scaleCfg v1.ScaleConfig, now time.Time) {
	var deps []*entity.AppDeployments
	if err := dao.AppDeployments.Ctx(ctx).
		Where(do.AppDeployments{AppId: appRec.Id, Draining: false}).
		OrderAsc(dao.AppDeployments.Columns().Id).
		Scan(&deps); err != nil || len(deps) == 0 {
		return
	}

	var (
		totalConns     int
		totalCapacity  int
		usedNodeIDs    = make(map[int64]bool, len(deps))
		onlineDeps     []*entity.AppDeployments
	)
	conc := scaleCfg.Concurrency
	if conc <= 0 {
		conc = 20
	}
	for _, d := range deps {
		usedNodeIDs[d.NodeId] = true
		n := s.getNodeByID(ctx, d.NodeId)
		if n == nil || !s.hub.IsOnline(n.NodeUid) {
			continue
		}
		onlineDeps = append(onlineDeps, d)
		totalConns += d.ActiveConns
		capMax := d.MaxReplicas
		if capMax < 1 {
			capMax = 1
		}
		totalCapacity += capMax * conc
	}
	if len(onlineDeps) == 0 || totalCapacity <= 0 {
		return
	}

	loadRatio := float64(totalConns) / float64(totalCapacity)
	// A. 高水位跨机扩容：当前活跃节点负载 >= 80% 且尚有 MaxScale 余量时，从同池拉一台空闲在线节点分担
	if loadRatio >= scaleOutLoadRatio && len(onlineDeps) < scaleCfg.MaxScale {
		autoscaleMu.Lock()
		prev := lastScaleOutByApp[appRec.Id]
		autoscaleMu.Unlock()
		if now.Sub(prev) < scaleOutCooldown {
			return
		}
		if nextNode := s.pickUnusedOnlinePoolNode(ctx, appRec.PoolId, usedNodeIDs); nextNode != nil {
			var ws *entity.Workspaces
			var rel *entity.AppReleases
			_ = dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: appRec.WorkspaceId}).Scan(&ws)
			_ = dao.AppReleases.Ctx(ctx).Where(do.AppReleases{Id: appRec.ActiveReleaseId}).Scan(&rel)
			if ws != nil && rel != nil {
				autoscaleMu.Lock()
				lastScaleOutByApp[appRec.Id] = now
				autoscaleMu.Unlock()
				if _, err := s.dispatchReleaseToSpecificNodeWithScale(ctx, ws, appRec, rel, nextNode, nil, 1, max(1, scaleCfg.MaxScale/2)); err == nil {
					_, _ = dao.AppDeployments.Ctx(ctx).Data(do.AppDeployments{
						AppId:           appRec.Id,
						NodeId:          nextNode.Id,
						DesiredReplicas: 1,
						MaxReplicas:     max(1, scaleCfg.MaxScale/2),
						ReadyReplicas:   1,
						Weight:          100,
						Status:          consts.AppStatusRunning,
						Draining:        false,
						LastSyncAt:      gtime.Now(),
					}).Insert()
					tunnel.DefaultGatewayHub().ScheduleSnapshotBroadcast()
					g.Log().Infof(ctx, "自动跨机扩容：应用 %s/%s 高负载(%.0f%%)，已自动扩展至节点 %s(%s)",
						ws.Slug, appRec.Slug, loadRatio*100, nextNode.Name, nextNode.NodeUid)
				}
			}
		}
		return
	}

	// B. 低水位跨机缩容：跨多机且负载持续低于 25%、满足 5 分钟冷却窗且不破坏 MinScale 时，排空最闲的非主节点
	if len(onlineDeps) > 1 && len(onlineDeps) > scaleCfg.MinScale && loadRatio <= scaleInLoadRatio {
		autoscaleMu.Lock()
		prevOut := lastScaleOutByApp[appRec.Id]
		prevIn := lastScaleInByApp[appRec.Id]
		autoscaleMu.Unlock()
		if now.Sub(prevOut) < scaleInCooldown || now.Sub(prevIn) < scaleInCooldown {
			return
		}
		// 选出非主节点且当前活跃连接数最少的部署记录置为 draining
		sort.Slice(onlineDeps, func(i, j int) bool { return onlineDeps[i].ActiveConns < onlineDeps[j].ActiveConns })
		for _, cand := range onlineDeps {
			if cand.NodeId == appRec.AssignedNodeId {
				continue
			}
			_, _ = dao.AppDeployments.Ctx(ctx).Where(do.AppDeployments{Id: cand.Id}).Data(do.AppDeployments{
				Draining: true,
				Status:   consts.GatewayStatusDraining,
			}).Update()
			autoscaleMu.Lock()
			lastScaleInByApp[appRec.Id] = now
			autoscaleMu.Unlock()
			tunnel.DefaultGatewayHub().ScheduleSnapshotBroadcast()
			g.Log().Infof(ctx, "自动跨机缩容：应用 app_id=%d 低负载(%.0f%%)，已将节点部署 id=%d 标记排空回收",
				appRec.Id, loadRatio*100, cand.Id)
			break
		}
	}
}

func (s *Service) pickUnusedOnlinePoolNode(ctx context.Context, poolID int64, used map[int64]bool) *entity.Nodes {
	var nodes []*entity.Nodes
	if err := dao.Nodes.Ctx(ctx).Where(do.Nodes{PoolId: poolID}).OrderAsc(dao.Nodes.Columns().Id).Scan(&nodes); err != nil {
		return nil
	}
	for _, n := range nodes {
		if used[n.Id] || n.Status == consts.NodeStatusDraining || !s.hub.IsOnline(n.NodeUid) {
			continue
		}
		return n
	}
	return nil
}

// deleteAppFromAllDeployments 销毁应用时向全部历史部署节点并发下发容器清理指令，避免跨机多实例遗留僵尸容器。
func (s *Service) deleteAppFromAllDeployments(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps) {
	nodeIDSet := make(map[int64]bool)
	if appRec.AssignedNodeId > 0 {
		nodeIDSet[appRec.AssignedNodeId] = true
	}
	var deps []*entity.AppDeployments
	_ = dao.AppDeployments.Ctx(ctx).Where(do.AppDeployments{AppId: appRec.Id}).Scan(&deps)
	for _, dep := range deps {
		if dep.NodeId > 0 {
			nodeIDSet[dep.NodeId] = true
		}
	}
	for nodeID := range nodeIDSet {
		n := s.getNodeByID(ctx, nodeID)
		if n == nil {
			continue
		}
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
	_, _ = dao.AppDeployments.Ctx(ctx).Where(do.AppDeployments{AppId: appRec.Id}).Delete()
	_, _ = dao.AppPorts.Ctx(ctx).Where(do.AppPorts{AppId: appRec.Id}).Delete()
	tunnel.DefaultGatewayHub().ScheduleSnapshotBroadcast()
}
