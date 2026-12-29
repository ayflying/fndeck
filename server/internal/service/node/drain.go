package node

import (
	"context"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// resolveNodeEffectiveStatus 综合数据库持久化状态与隧道在线状态计算节点对外状态：
// 只要数据库显式标记为 draining，即始终优先呈现 draining（心跳与断线均不得擅自覆盖）。
func resolveNodeEffectiveStatus(dbStatus string, tunnelAlive bool) string {
	if dbStatus == consts.NodeStatusDraining {
		return consts.NodeStatusDraining
	}
	if tunnelAlive {
		return consts.NodeStatusOnline
	}
	if dbStatus == "" {
		return consts.NodeStatusOffline
	}
	return dbStatus
}

// SetNodeDraining 开启或取消算力节点排空维护状态（超管接口入口）：
//   - draining=true：写入 nodes.status=draining，阻断新应用调度与新发版落点，并立即广播边缘网关快照令边缘优先摘除该节点流量；
//   - draining=false：根据当前隧道连通状态恢复为 online 或 offline，重新恢复正常调度与流量承接。
func (s *Service) SetNodeDraining(ctx context.Context, nodeID int64, draining bool) (*entity.Nodes, v1.NodeItem, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, v1.NodeItem{}, err
	}
	if !authUser.IsSuperAdmin() || !authUser.HasScope(consts.ScopeAdminWrite) {
		return nil, v1.NodeItem{}, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可操作算力节点排空状态")
	}
	return s.SetNodeDrainingInternal(ctx, nodeID, draining, "manual")
}

// SetNodeDrainingInternal 供超管接口与后台自动更新引擎复用的算力节点排空状态切换实现。
func (s *Service) SetNodeDrainingInternal(ctx context.Context, nodeID int64, draining bool, reason string) (*entity.Nodes, v1.NodeItem, error) {
	var target *entity.Nodes
	if err := dao.Nodes.Ctx(ctx).Where(do.Nodes{Id: nodeID}).Scan(&target); err != nil {
		return nil, v1.NodeItem{}, gerror.Wrap(err, "查询算力节点失败")
	}
	if target == nil {
		return nil, v1.NodeItem{}, gerror.NewCode(gcode.CodeNotFound, "算力节点不存在")
	}

	var pool *entity.NodePools
	_ = dao.NodePools.Ctx(ctx).Where(do.NodePools{Id: target.PoolId}).Scan(&pool)
	poolSlug := ""
	if pool != nil {
		poolSlug = pool.Slug
	}

	tunnelAlive := s.hub.IsOnline(target.NodeUid)
	nextStatus := consts.NodeStatusOffline
	if draining {
		nextStatus = consts.NodeStatusDraining
	} else if tunnelAlive {
		nextStatus = consts.NodeStatusOnline
	}

	if _, err := dao.Nodes.Ctx(ctx).
		Where(do.Nodes{Id: target.Id}).
		Data(do.Nodes{Status: nextStatus}).
		Update(); err != nil {
		return nil, v1.NodeItem{}, gerror.Wrap(err, "更新算力节点排空状态失败")
	}
	target.Status = nextStatus
	defaultHeartbeatCoord.SyncDrainingState(target.NodeUid, draining)
	// 立即同步向全部在线边缘网关推送最新路由快照：draining=true 时边缘节点瞬时绕行，draining=false 时即时恢复接流
	tunnel.DefaultGatewayHub().PushSnapshotToAll()

	action := "node.undrain"
	if draining {
		action = "node.drain"
	}
	detail := map[string]any{
		"node_id":      target.Id,
		"node_name":    target.Name,
		"pool_slug":    poolSlug,
		"draining":     draining,
		"tunnel_alive": tunnelAlive,
	}
	if reason != "" {
		detail["reason"] = reason
	}
	audit.Record(ctx, action, "node", target.NodeUid, detail)

	return target, s.buildNodeItem(target, poolSlug, resolveNodeEffectiveStatus(nextStatus, tunnelAlive)), nil
}
