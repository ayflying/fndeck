package app

import (
	"context"
	"fmt"
	"sort"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"

	nodev1 "github.com/ayflying/fndeck/server/api/node/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// EvictAppsFromNode 将绑定或部署在指定算力节点上的全部应用零停机平滑驱逐到同计算池的其他在线算力节点：
//  1. 同池迁移不改动 PG / Redis 数据节点，全程零数据冻结、不中断业务读写；
//  2. 若应用本身已跨多机部署且在其他非排空在线节点存在健康副本：直接切换主节点（如需要）、移除该节点部署并清理容器；
//  3. 若应用仅落在当前节点：严格遵循「先在目标在线节点下发并就绪 → 原子切换 apps.assigned_node_id 与 app_deployments 并广播边缘快照 → 最后清理旧节点容器」的零停机顺序；
//  4. 任一应用驱逐失败时 100% 保留在原节点继续服务，绝不误删旧容器或中断业务。
func (s *Service) EvictAppsFromNode(
	ctx context.Context,
	srcNode *entity.Nodes,
	targetNodeID int64,
) (evicted, skipped, failed int, items []nodev1.NodeEvictAppResult, err error) {
	if srcNode == nil {
		return 0, 0, 0, nil, gerror.NewCode(gcode.CodeNotFound, "待驱逐算力节点不存在")
	}

	// 若调用方显式指定了同池目标算力节点，提前校验其存在、同池、非自身、在线且未处于排空态
	var pinnedTarget *entity.Nodes
	if targetNodeID > 0 {
		if targetNodeID == srcNode.Id {
			return 0, 0, 0, nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "目标算力节点不能与待排空节点相同")
		}
		pinnedTarget = s.getNodeByID(ctx, targetNodeID)
		if pinnedTarget == nil {
			return 0, 0, 0, nil, gerror.NewCode(gcode.CodeNotFound, "指定的目标算力节点不存在")
		}
		if pinnedTarget.PoolId != srcNode.PoolId {
			return 0, 0, 0, nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "算力节点排空驱逐仅支持在同计算池内切换节点；跨计算池请使用应用级「迁移节点池」")
		}
		if pinnedTarget.Status == consts.NodeStatusDraining {
			return 0, 0, 0, nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "目标算力节点 %s 当前也处于排空维护态，无法承接应用", pinnedTarget.Name)
		}
		if !s.hub.IsOnline(pinnedTarget.NodeUid) {
			return 0, 0, 0, nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "目标算力节点 %s 当前离线，无法承接应用", pinnedTarget.Name)
		}
	}

	// 汇总所有归属、部署或实际托管在 srcNode 上的应用（去重按 ID 排序）
	appMap := make(map[int64]*entity.Apps)
	var assignedApps []*entity.Apps
	if err = dao.Apps.Ctx(ctx).Where(do.Apps{AssignedNodeId: srcNode.Id}).Scan(&assignedApps); err != nil {
		return 0, 0, 0, nil, gerror.Wrap(err, "查询节点绑定应用失败")
	}
	for _, a := range assignedApps {
		appMap[a.Id] = a
	}

	var depRows []*entity.AppDeployments
	if err = dao.AppDeployments.Ctx(ctx).Where(do.AppDeployments{NodeId: srcNode.Id}).Scan(&depRows); err == nil && len(depRows) > 0 {
		depAppIDs := make([]int64, 0, len(depRows))
		for _, d := range depRows {
			if _, ok := appMap[d.AppId]; !ok {
				depAppIDs = append(depAppIDs, d.AppId)
			}
		}
		if len(depAppIDs) > 0 {
			var extraApps []*entity.Apps
			if dao.Apps.Ctx(ctx).WhereIn(dao.Apps.Columns().Id, depAppIDs).Scan(&extraApps) == nil {
				for _, a := range extraApps {
					appMap[a.Id] = a
				}
			}
		}
	}

	// 兜底检查同池中因历史状态仅在 Agent 内存托管的应用
	var poolApps []*entity.Apps
	if dao.Apps.Ctx(ctx).Where(do.Apps{PoolId: srcNode.PoolId}).Scan(&poolApps) == nil {
		for _, a := range poolApps {
			if _, ok := appMap[a.Id]; !ok && s.hub.IsAppHostedOnNode(srcNode.NodeUid, a.Id) {
				appMap[a.Id] = a
			}
		}
	}

	if len(appMap) == 0 {
		return 0, 0, 0, []nodev1.NodeEvictAppResult{}, nil
	}

	appList := make([]*entity.Apps, 0, len(appMap))
	wsIDs := make([]int64, 0, len(appMap))
	seenWS := make(map[int64]bool)
	for _, a := range appMap {
		appList = append(appList, a)
		if !seenWS[a.WorkspaceId] {
			seenWS[a.WorkspaceId] = true
			wsIDs = append(wsIDs, a.WorkspaceId)
		}
	}
	sort.Slice(appList, func(i, j int) bool { return appList[i].Id < appList[j].Id })

	wsMap := make(map[int64]*entity.Workspaces)
	if len(wsIDs) > 0 {
		var wss []*entity.Workspaces
		if dao.Workspaces.Ctx(ctx).WhereIn(dao.Workspaces.Columns().Id, wsIDs).Scan(&wss) == nil {
			for _, w := range wss {
				wsMap[w.Id] = w
			}
		}
	}

	items = make([]nodev1.NodeEvictAppResult, 0, len(appList))
	for _, appRec := range appList {
		ws := wsMap[appRec.WorkspaceId]
		wsSlug := ""
		if ws != nil {
			wsSlug = ws.Slug
		}
		resItem := s.evictSingleAppFromNode(ctx, srcNode, pinnedTarget, ws, appRec)
		resItem.WorkspaceSlug = wsSlug
		items = append(items, resItem)
		switch resItem.Action {
		case "moved", "removed_replica", "reassigned":
			evicted++
		case "skipped":
			skipped++
		default:
			failed++
		}
	}

	tunnel.DefaultGatewayHub().ScheduleSnapshotBroadcast()
	audit.Record(ctx, "node.evict_apps", "node", srcNode.NodeUid, map[string]any{
		"node_id":        srcNode.Id,
		"node_name":      srcNode.Name,
		"target_node_id": targetNodeID,
		"evicted_count":  evicted,
		"skipped_count":  skipped,
		"failed_count":   failed,
	})
	return evicted, skipped, failed, items, nil
}

func (s *Service) evictSingleAppFromNode(
	ctx context.Context,
	srcNode *entity.Nodes,
	pinnedTarget *entity.Nodes,
	ws *entity.Workspaces,
	appRec *entity.Apps,
) nodev1.NodeEvictAppResult {
	base := nodev1.NodeEvictAppResult{
		AppId:   appRec.Id,
		AppSlug: appRec.Slug,
	}

	if migrationguard.IsAppMigratingStatus(appRec.Status) {
		base.Action = "skipped"
		base.Message = "应用当前正处于跨池迁移中，已跳过"
		return base
	}

	// 1. 检查是否已有其他同池在线非排空部署节点（多机高可用场景直接摘除本节点即可，零停机）
	var appDeps []*entity.AppDeployments
	_ = dao.AppDeployments.Ctx(ctx).Where(do.AppDeployments{AppId: appRec.Id}).OrderAsc(dao.AppDeployments.Columns().Id).Scan(&appDeps)
	var otherHealthyNode *entity.Nodes
	for _, d := range appDeps {
		if d.NodeId == srcNode.Id || d.Draining {
			continue
		}
		if n := s.getNodeByID(ctx, d.NodeId); n != nil && n.Status != consts.NodeStatusDraining && s.hub.IsOnline(n.NodeUid) {
			otherHealthyNode = n
			break
		}
	}

	wsSlug := ""
	if ws != nil {
		wsSlug = ws.Slug
	}

	if otherHealthyNode != nil && (pinnedTarget == nil || pinnedTarget.Id == otherHealthyNode.Id) {
		// 先将主节点指针迁到健康备节点并删除待排空节点部署记录，立刻广播边缘网关快照摘流
		if appRec.AssignedNodeId == srcNode.Id {
			if _, err := dao.Apps.Ctx(ctx).
				Where(do.Apps{Id: appRec.Id}).
				Data(do.Apps{AssignedNodeId: otherHealthyNode.Id}).
				Update(); err != nil {
				base.Action = "failed"
				base.Message = "切换应用主算力节点失败：" + err.Error()
				return base
			}
		}
		_, _ = dao.AppDeployments.Ctx(ctx).Where(do.AppDeployments{AppId: appRec.Id, NodeId: srcNode.Id}).Delete()
		// 同步推送路由快照确保所有边缘网关已彻底切流至健康备节点，再清理旧节点容器
		tunnel.DefaultGatewayHub().PushSnapshotToAll()
		s.cleanupAppOnEvictedNode(ctx, srcNode, appRec.Id, wsSlug, appRec.Slug)

		base.Action = "removed_replica"
		base.TargetNodeName = otherHealthyNode.Name
		base.Message = fmt.Sprintf("已在同池健康节点 %s 持续承接流量，并移除本节点副本", otherHealthyNode.Name)
		return base
	}

	// 2. 单节点应用：在同计算池挑选目标在线非排空节点
	targetNode := pinnedTarget
	if targetNode == nil {
		var selErr error
		targetNode, selErr = s.nodeSvc.SelectBestOnlineNode(ctx, srcNode.PoolId, srcNode.Id, true)
		if selErr != nil {
			base.Action = "failed"
			base.Message = "挑选同池承接节点失败：" + selErr.Error()
			return base
		}
	}
	if targetNode == nil {
		base.Action = "failed"
		base.Message = "同计算池内暂无其他在线可用算力节点，已保留在原节点（未中断服务）"
		return base
	}

	scaleCfg := parseScaleConfig(appRec.ScaleConfigJson, targetNode.DriverType)

	// 2a. 尚未发版的应用：仅更新主节点归属与部署记录即可
	if appRec.ActiveReleaseId <= 0 || ws == nil {
		if _, err := dao.Apps.Ctx(ctx).
			Where(do.Apps{Id: appRec.Id}).
			Data(do.Apps{AssignedNodeId: targetNode.Id}).
			Update(); err != nil {
			base.Action = "failed"
			base.Message = "更新未发版应用归属节点失败：" + err.Error()
			return base
		}
		s.replacePrimaryDeployment(ctx, appRec.Id, targetNode.Id, scaleCfg, appRec.Status)
		base.Action = "reassigned"
		base.TargetNodeName = targetNode.Name
		base.Message = fmt.Sprintf("应用尚未发版，已将调度归属平稳转移至节点 %s", targetNode.Name)
		return base
	}

	// 2b. 已发版应用：先在目标节点完成版本预热与容器就绪，再原子切流并清理旧节点容器（零停机、不丢数据）
	var activeRel *entity.AppReleases
	if err := dao.AppReleases.Ctx(ctx).Where(do.AppReleases{Id: appRec.ActiveReleaseId}).Scan(&activeRel); err != nil || activeRel == nil {
		base.Action = "failed"
		base.Message = "加载应用活跃版本失败，已保留在原节点"
		return base
	}

	candidate := *appRec
	candidate.AssignedNodeId = targetNode.Id
	applyRes, dErr := s.dispatchReleaseToSpecificNode(ctx, ws, &candidate, activeRel, targetNode, nil)
	if dErr != nil {
		base.Action = "failed"
		base.TargetNodeName = targetNode.Name
		base.Message = fmt.Sprintf("在目标节点 %s 预热部署失败（原节点保持运行不受影响）：%v", targetNode.Name, dErr)
		return base
	}

	newStatus := appRec.Status
	if applyRes != nil && applyRes.Status != "" {
		newStatus = applyRes.Status
	} else if scaleCfg.MinScale > 0 {
		newStatus = consts.AppStatusRunning
	} else {
		newStatus = consts.AppStatusSleeping
	}

	if _, err := dao.Apps.Ctx(ctx).
		Where(do.Apps{Id: appRec.Id}).
		Data(do.Apps{
			AssignedNodeId: targetNode.Id,
			Status:         newStatus,
		}).Update(); err != nil {
		// 切流落库失败时清理目标侧预热容器，确保原节点 100% 完好
		s.cleanupAppOnEvictedNode(ctx, targetNode, appRec.Id, wsSlug, appRec.Slug)
		base.Action = "failed"
		base.TargetNodeName = targetNode.Name
		base.Message = "更新应用目标节点路由失败（已自动回滚目标预热容器）：" + err.Error()
		return base
	}

	// 原子替换 app_deployments 并同步向全部在线边缘网关推送最新路由快照，确认切流后再清理旧节点容器
	s.replacePrimaryDeployment(ctx, appRec.Id, targetNode.Id, scaleCfg, newStatus)
	tunnel.DefaultGatewayHub().PushSnapshotToAll()
	// 切流完成后再清理源排空节点上的旧容器
	s.cleanupAppOnEvictedNode(ctx, srcNode, appRec.Id, wsSlug, appRec.Slug)

	g.Log().Infof(ctx, "算力节点排空驱逐完成：app=%s/%s %s(%s) -> %s(%s)",
		wsSlug, appRec.Slug, srcNode.Name, srcNode.NodeUid, targetNode.Name, targetNode.NodeUid)

	base.Action = "moved"
	base.TargetNodeName = targetNode.Name
	base.Message = fmt.Sprintf("已零停机迁移至同池节点 %s 并清理原节点容器", targetNode.Name)
	return base
}

func (s *Service) cleanupAppOnEvictedNode(ctx context.Context, node *entity.Nodes, appID int64, wsSlug, appSlug string) {
	if node == nil || node.NodeUid == "" || appID <= 0 {
		return
	}
	if s.hub.IsOnline(node.NodeUid) {
		if err := s.hub.CallControl(ctx, node.NodeUid, tunnel.CmdDeleteApp, tunnel.DeleteAppRequest{
			AppID:         appID,
			WorkspaceSlug: wsSlug,
			AppSlug:       appSlug,
		}, nil); err != nil {
			g.Log().Warningf(ctx, "排空清理节点 %s 旧应用容器 app_id=%d 失败（将登记重连清理）：%v", node.Name, appID, err)
			recordStaleCleanup(node.NodeUid, staleAppCleanup{
				AppID:         appID,
				WorkspaceSlug: wsSlug,
				AppSlug:       appSlug,
			})
			return
		}
		s.hub.UnmarkAppHosted(node.NodeUid, appID)
		return
	}
	recordStaleCleanup(node.NodeUid, staleAppCleanup{
		AppID:         appID,
		WorkspaceSlug: wsSlug,
		AppSlug:       appSlug,
	})
}
