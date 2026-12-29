package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"golang.org/x/sync/singleflight"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

type staleAppCleanup struct {
	AppID         int64
	WorkspaceSlug string
	AppSlug       string
}

var (
	reconcileGroup singleflight.Group

	staleCleanupMu sync.Mutex
	// pendingCleanups 记录应用从离线节点漂移走后的待清理清单，待旧节点重连时下发 CmdDeleteApp 防僵尸双跑
	pendingCleanups = make(map[string]map[int64]staleAppCleanup)
)

func recordStaleCleanup(oldNodeUID string, item staleAppCleanup) {
	if oldNodeUID == "" || item.AppID <= 0 {
		return
	}
	staleCleanupMu.Lock()
	if pendingCleanups[oldNodeUID] == nil {
		pendingCleanups[oldNodeUID] = make(map[int64]staleAppCleanup)
	}
	pendingCleanups[oldNodeUID][item.AppID] = item
	staleCleanupMu.Unlock()
}

func takeStaleCleanups(nodeUID string) []staleAppCleanup {
	staleCleanupMu.Lock()
	m := pendingCleanups[nodeUID]
	delete(pendingCleanups, nodeUID)
	staleCleanupMu.Unlock()
	if len(m) == 0 {
		return nil
	}
	res := make([]staleAppCleanup, 0, len(m))
	for _, v := range m {
		res = append(res, v)
	}
	return res
}

// EnsureAppReady 供网关在以下两种场景自动自愈，内部使用 singleflight 合并同应用的并发恢复请求：
// 1. preferFailover=true：目标节点离线超过宽限期（或处于 draining），将活跃版本自动漂移至同池最优在线节点；
// 2. preferFailover=false：目标节点在线但刚断电重启导致内存未托管该应用，自动重发当前活跃版本拉起。
func (s *Service) EnsureAppReady(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps, preferFailover bool) (*entity.Nodes, error) {
	if ws == nil || appRec == nil {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "应用上下文缺失")
	}
	if appRec.ActiveReleaseId <= 0 {
		return nil, gerror.NewCode(gcode.CodeNotFound, "应用尚未发布任何活跃版本，无法自动拉起")
	}

	key := fmt.Sprintf("reconcile-app-%d-%v", appRec.Id, preferFailover)
	v, err, _ := reconcileGroup.Do(key, func() (any, error) {
		// 使用独立超时上下文，避免首个客户端取消请求中断整次自愈下发
		recCtx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()

		// 重新读取数据库最新应用绑定，避免并发场景已被其他协程漂移完成
		var freshApp *entity.Apps
		if err := dao.Apps.Ctx(recCtx).Where(do.Apps{Id: appRec.Id}).Scan(&freshApp); err != nil || freshApp == nil {
			return nil, gerror.NewCode(gcode.CodeNotFound, "目标应用不存在")
		}
		if freshApp.ActiveReleaseId <= 0 {
			return nil, gerror.NewCode(gcode.CodeNotFound, "应用尚未发布活跃版本")
		}
		if migrationguard.IsAppMigratingStatus(freshApp.Status) {
			return nil, migrationguard.ErrAppMigrating()
		}
		var rel *entity.AppReleases
		if err := dao.AppReleases.Ctx(recCtx).Where(do.AppReleases{Id: freshApp.ActiveReleaseId}).Scan(&rel); err != nil || rel == nil {
			return nil, gerror.NewCode(gcode.CodeNotFound, "应用活跃版本记录不存在")
		}

		curNode := s.getNodeByID(recCtx, freshApp.AssignedNodeId)

		if preferFailover {
			// 若并发期间节点已恢复在线或已被迁移到在线节点，则无需再次漂移
			if curNode != nil && s.hub.IsOnline(curNode.NodeUid) {
				if curNode.DriverType == consts.DriverDocker && !s.hub.IsAppHostedOnNode(curNode.NodeUid, freshApp.Id) {
					if _, dErr := s.dispatchReleaseToSpecificNode(recCtx, ws, freshApp, rel, curNode, nil); dErr != nil {
						return nil, dErr
					}
				}
				return curNode, nil
			}
			// 宽限期保护：防止节点短暂网络抖动（如 3 秒重连）误触发跨机漂移
			if curNode != nil && !s.nodeSvc.IsNodeEligibleForFailover(curNode) {
				return nil, gerror.NewCode(gcode.CodeOperationFailed, "目标执行节点短暂离线，等待宽限期内自动重连")
			}
			excludeID := int64(0)
			if curNode != nil {
				excludeID = curNode.Id
			}
			nextNode, selErr := s.nodeSvc.SelectBestOnlineNode(recCtx, freshApp.PoolId, excludeID, true)
			if selErr != nil || nextNode == nil {
				return nil, gerror.NewCode(gcode.CodeNotFound, "同节点池内暂无其他可用在线节点")
			}

			res, dErr := s.dispatchReleaseToSpecificNode(recCtx, ws, freshApp, rel, nextNode, nil)
			if dErr != nil {
				return nil, dErr
			}
			newStatus := res.Status
			if newStatus == "" {
				newStatus = consts.AppStatusRunning
			}
			if _, uErr := dao.Apps.Ctx(recCtx).
				Where(do.Apps{Id: freshApp.Id}).
				Data(do.Apps{
					AssignedNodeId: nextNode.Id,
					Status:         newStatus,
				}).Update(); uErr != nil {
				return nil, gerror.Wrap(uErr, "更新故障转移后的目标节点失败")
			}
			// 同步替换 app_deployments 并刷新边缘网关路由快照，避免边缘入口仍路由到已离线旧节点
			scaleCfg := parseScaleConfig(freshApp.ScaleConfigJson, nextNode.DriverType)
			s.replacePrimaryDeployment(recCtx, freshApp.Id, nextNode.Id, scaleCfg, newStatus)
			if curNode != nil && curNode.NodeUid != "" {
				recordStaleCleanup(curNode.NodeUid, staleAppCleanup{
					AppID:         freshApp.Id,
					WorkspaceSlug: ws.Slug,
					AppSlug:       freshApp.Slug,
				})
			}
			g.Log().Infof(recCtx, "应用 %s/%s 已从离线节点自动故障转移至在线节点 %s(%s)",
				ws.Slug, freshApp.Slug, nextNode.Name, nextNode.NodeUid)
			audit.Record(recCtx, "app.auto_failover", "app", ws.Slug+"/"+freshApp.Slug, map[string]any{
				"from_node_id": excludeID,
				"to_node_id":   nextNode.Id,
				"to_node_uid":  nextNode.NodeUid,
				"release_id":   rel.Id,
			})
			return nextNode, nil
		}

		// 同节点断电重启后的按需自愈：节点在线但内存尚未托管该应用
		if curNode == nil || !s.hub.IsOnline(curNode.NodeUid) {
			return nil, gerror.NewCode(gcode.CodeNotFound, "目标执行节点当前离线")
		}
		if s.hub.IsAppHostedOnNode(curNode.NodeUid, freshApp.Id) {
			return curNode, nil
		}
		res, dErr := s.dispatchReleaseToSpecificNode(recCtx, ws, freshApp, rel, curNode, nil)
		if dErr != nil {
			return nil, dErr
		}
		if res.Status != "" && res.Status != freshApp.Status {
			_, _ = dao.Apps.Ctx(recCtx).
				Where(do.Apps{Id: freshApp.Id}).
				Data(do.Apps{Status: res.Status}).Update()
		}
		g.Log().Infof(recCtx, "应用 %s/%s 已在重连节点 %s(%s) 完成首包自动自愈恢复",
			ws.Slug, freshApp.Slug, curNode.Name, curNode.NodeUid)
		return curNode, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*entity.Nodes), nil
}

// ReconcileNodeOnConnect 在算力节点刚建立长连接上线时异步执行两项自愈对账：
// 1. 清理因故障转移已迁往其他节点的僵尸旧容器；
// 2. 低并发（最多 2 个并行）恢复本节点上的常驻应用（min_scale >= 1），按需休眠应用留待首包触发。
func (s *Service) ReconcileNodeOnConnect(ctx context.Context, nodeUID string) {
	// 稍候 1.5 秒待节点初始化和首条心跳落稳后再开始控制指令下发
	select {
	case <-time.After(1500 * time.Millisecond):
	case <-ctx.Done():
		return
	}
	if !s.hub.IsOnline(nodeUID) {
		return
	}

	recCtx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// 1. 清理此前漂移走的应用在旧节点上的残留容器
	for _, item := range takeStaleCleanups(nodeUID) {
		var curApp *entity.Apps
		if err := dao.Apps.Ctx(recCtx).Where(do.Apps{Id: item.AppID}).Scan(&curApp); err == nil && curApp != nil {
			// 若应用后来又回迁到本节点则跳过清理
			if n := s.getNodeByID(recCtx, curApp.AssignedNodeId); n != nil && n.NodeUid == nodeUID {
				continue
			}
		}
		_ = s.hub.CallControl(recCtx, nodeUID, tunnel.CmdDeleteApp, tunnel.DeleteAppRequest{
			AppID:         item.AppID,
			WorkspaceSlug: item.WorkspaceSlug,
			AppSlug:       item.AppSlug,
		}, nil)
		s.hub.UnmarkAppHosted(nodeUID, item.AppID)
		g.Log().Infof(recCtx, "节点 %s 重连对账：已清理已漂移应用 %s/%s 的残留容器", nodeUID, item.WorkspaceSlug, item.AppSlug)
	}

	var nodeRec *entity.Nodes
	if err := dao.Nodes.Ctx(recCtx).Where(do.Nodes{NodeUid: nodeUID}).Scan(&nodeRec); err != nil || nodeRec == nil {
		return
	}
	var boundApps []*entity.Apps
	if err := dao.Apps.Ctx(recCtx).
		Where(do.Apps{AssignedNodeId: nodeRec.Id}).
		Scan(&boundApps); err != nil || len(boundApps) == 0 {
		return
	}

	// 2. 分批（并发上限 2）恢复本节点上的常驻应用，避免通电重启瞬间打爆宿主机 CPU/IO
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for _, a := range boundApps {
		if a.ActiveReleaseId <= 0 || migrationguard.IsAppMigratingStatus(a.Status) {
			continue
		}
		scaleCfg := parseScaleConfig(a.ScaleConfigJson, nodeRec.DriverType)
		if scaleCfg.MinScale <= 0 {
			continue
		}
		if s.hub.IsAppHostedOnNode(nodeUID, a.Id) {
			continue
		}

		appCopy := a
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if !s.hub.IsOnline(nodeUID) {
				return
			}
			var ws *entity.Workspaces
			if err := dao.Workspaces.Ctx(recCtx).Where(do.Workspaces{Id: appCopy.WorkspaceId}).Scan(&ws); err != nil || ws == nil {
				return
			}
			if _, err := s.EnsureAppReady(recCtx, ws, appCopy, false); err != nil {
				g.Log().Warningf(recCtx, "节点 %s 重连恢复常驻应用 %s/%s 失败: %v", nodeUID, ws.Slug, appCopy.Slug, err)
			}
		}()
	}
	wg.Wait()
}

// RefreshAppDataEndpoints 在数据代理拓扑恢复或端口变更时，为缺失/过期数据代理端点的已托管应用自动重新下发当前活跃版本。
// 休眠应用（replicas=0）会无感重建冷备容器壳；运行中应用执行平滑零停机滚动替换。
func (s *Service) RefreshAppDataEndpoints(ctx context.Context, appID int64, reason string) error {
	if appID <= 0 {
		return nil
	}
	key := fmt.Sprintf("refresh-data-ep-%d", appID)
	_, err, _ := reconcileGroup.Do(key, func() (any, error) {
		refCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()

		var appRec *entity.Apps
		if err := dao.Apps.Ctx(refCtx).Where(do.Apps{Id: appID}).Scan(&appRec); err != nil || appRec == nil {
			return nil, nil
		}
		if appRec.ActiveReleaseId <= 0 || migrationguard.IsAppMigratingStatus(appRec.Status) {
			return nil, nil
		}
		var ws *entity.Workspaces
		if err := dao.Workspaces.Ctx(refCtx).Where(do.Workspaces{Id: appRec.WorkspaceId}).Scan(&ws); err != nil || ws == nil {
			return nil, nil
		}
		var rel *entity.AppReleases
		if err := dao.AppReleases.Ctx(refCtx).Where(do.AppReleases{Id: appRec.ActiveReleaseId}).Scan(&rel); err != nil || rel == nil {
			return nil, nil
		}

		// 收集该应用所有已部署节点（兼容多节点与单节点）
		var deps []*entity.AppDeployments
		_ = dao.AppDeployments.Ctx(refCtx).Where(do.AppDeployments{AppId: appRec.Id}).Scan(&deps)
		nodeIDSet := make(map[int64]struct{})
		var nodeIDs []int64
		for _, dep := range deps {
			if dep.NodeId > 0 {
				if _, dup := nodeIDSet[dep.NodeId]; !dup {
					nodeIDSet[dep.NodeId] = struct{}{}
					nodeIDs = append(nodeIDs, dep.NodeId)
				}
			}
		}
		if len(nodeIDs) == 0 && appRec.AssignedNodeId > 0 {
			nodeIDs = []int64{appRec.AssignedNodeId}
		}

		var firstErr error
		for _, nid := range nodeIDs {
			nodeRec := s.getNodeByID(refCtx, nid)
			if nodeRec == nil || !s.hub.IsOnline(nodeRec.NodeUid) {
				continue
			}
			if !s.hub.IsAppHostedOnNode(nodeRec.NodeUid, appRec.Id) {
				continue
			}
			copyApp := *appRec
			copyApp.AssignedNodeId = nodeRec.Id
			if _, dErr := s.dispatchReleaseToSpecificNode(refCtx, ws, &copyApp, rel, nodeRec, nil); dErr != nil {
				if firstErr == nil {
					firstErr = dErr
				}
				continue
			}
			g.Log().Infof(refCtx, "数据代理端点自动自愈完成：app=%s/%s node=%s(%s) reason=%s",
				ws.Slug, appRec.Slug, nodeRec.Name, nodeRec.NodeUid, reason)
		}
		return nil, firstErr
	})
	return err
}
