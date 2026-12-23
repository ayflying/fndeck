package admin

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/admin/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	svcNode "github.com/ayflying/fndeck/server/internal/service/node"
	"github.com/ayflying/fndeck/server/internal/service/policy"
	"github.com/ayflying/fndeck/server/internal/service/resourcehistory"
)

func (s *Service) dashboardResources(ctx context.Context, user *bizctx.AuthUser, wsID int64, req *v1.DashboardReq, res *v1.DashboardRes) error {
	minutes := req.ResourceMinutes
	switch minutes {
	case 0:
		minutes = 60
	case 15, 60, 360, 1440:
	default:
		return gerror.NewCode(gcode.CodeInvalidParameter, "资源时间范围仅支持 15、60、360 或 1440 分钟")
	}
	// 节点与资源池监控仅对平台超级管理员可见；普通用户不返回节点池与宿主机指标
	if user == nil || !user.IsSuperAdmin() {
		if strings.TrimSpace(req.ResourceUID) != "" {
			return gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可查看节点资源监控")
		}
		if res != nil {
			res.Pools = []v1.DashboardPoolSummary{}
			res.Resources = []v1.DashboardResource{}
			res.ResourceSeries = []v1.DashboardResourcePoint{}
		}
		return nil
	}
	var (
		pools  []*entity.NodePools
		nodes  []*entity.Nodes
		grants map[int64]bool
	)
	if !user.IsSuperAdmin() {
		p, err := policy.ResolveUserPolicy(ctx, user.UserId)
		if err != nil {
			return gerror.Wrap(err, "读取用户组节点池授权失败")
		}
		grants = p.AllowedPoolIDs
	}
	if err := dao.NodePools.Ctx(ctx).OrderAsc(dao.NodePools.Columns().Id).Scan(&pools); err != nil {
		return gerror.Wrap(err, "查询节点池失败")
	}
	ids := visibleDashboardPools(user, wsID, grants, pools, res)
	if len(ids) > 0 {
		c := dao.Nodes.Columns()
		if err := dao.Nodes.Ctx(ctx).Fields(c.NodeUid, c.Name, c.PoolId, c.Status, c.LastHeartbeatAt, c.MetricsJson, c.CreatedAt).WhereIn(c.PoolId, ids).OrderAsc(c.Id).Scan(&nodes); err != nil {
			return gerror.Wrap(err, "查询节点快照失败")
		}
	}
	now := time.Now().Unix()
	since, err := collectResources(res, nodes, strings.TrimSpace(req.ResourceUID), now, s.hub.IsOnline)
	if err != nil {
		return err
	}
	history := resourcehistory.ReadManySince(ctx, since, minutes)
	res.ResourceSeries = aggregateResources(history, minutes, now)
	return nil
}

// 与节点列表共享授权判断。在查询节点、读取历史和统计池水位之前统一限定范围。
func visibleDashboardPools(user *bizctx.AuthUser, wsID int64, grants map[int64]bool, pools []*entity.NodePools, res *v1.DashboardRes) []int64 {
	ids := make([]int64, 0, len(pools))
	res.Pools = make([]v1.DashboardPoolSummary, 0, len(pools))
	for _, p := range pools {
		if !svcNode.CanAccessPoolWithGroup(user, p, wsID, grants) {
			continue
		}
		ids = append(ids, p.Id)
		res.Pools = append(res.Pools, v1.DashboardPoolSummary{Id: p.Id, Name: p.Name, Slug: p.Slug, DriverType: p.DriverType})
	}
	return ids
}

func collectResources(res *v1.DashboardRes, nodes []*entity.Nodes, uid string, now int64, isOnline func(string) bool) (map[string]int64, error) {
	var (
		indices = make(map[int64]int, len(res.Pools))
		stats   = make([]metricTotals, len(res.Pools))
		since   = make(map[string]int64)
	)
	for i, p := range res.Pools {
		indices[p.Id] = i
	}
	res.Resources = make([]v1.DashboardResource, 0, len(nodes))
	for _, n := range nodes {
		idx, ok := indices[n.PoolId]
		if !ok {
			continue
		}
		pool := &res.Pools[idx]
		pool.TotalNodes++
		res.TotalNodes++
		online := n.Status == consts.NodeStatusOnline && isOnline(n.NodeUid)
		if online {
			pool.OnlineNodes++
			res.OnlineNodes++
			if pool.DriverType == consts.DriverK3sKnative {
				res.K3sOnlineNodes++
			} else {
				res.DockerOnlineNodes++
			}
		}
		snap := resourceSnapshot(n, pool.Name, online, now)
		res.Resources = append(res.Resources, snap)
		stats[idx].add(snap.Metrics)
		// 绝不将请求中的原始 UID 传入历史存储，只使用已授权记录的 UID 和创建时间。
		if uid == "" || uid == n.NodeUid {
			since[n.NodeUid] = 0
			if n.CreatedAt != nil {
				since[n.NodeUid] = n.CreatedAt.Unix()
			}
		}
	}
	if uid != "" && len(since) == 0 {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "节点不存在或无权访问")
	}
	for i := range res.Pools {
		res.Pools[i].AvgCPUPct = math.Round(stats[i].mean("cpu_percent")*10) / 10
		res.Pools[i].AvgMemPct = math.Round(stats[i].mean("mem_percent")*10) / 10
	}
	return since, nil
}

func resourceSnapshot(n *entity.Nodes, pool string, online bool, now int64) v1.DashboardResource {
	snap := v1.DashboardResource{UID: n.NodeUid, Name: n.Name, Pool: pool, Online: online, Metrics: map[string]float64{}}
	if n.LastHeartbeatAt == nil || n.LastHeartbeatAt.IsZero() {
		return snap
	}
	snap.Time = n.LastHeartbeatAt.Unix()
	// 隧道在线不等于采集正常；缺心跳、过期或离线时保留最后心跳时间，不展示旧值。
	if online && snap.Time <= now && now-snap.Time <= 60 {
		var raw map[string]any
		if json.Unmarshal([]byte(n.MetricsJson), &raw) == nil {
			if values := resourcehistory.Clean(raw); len(values) > 0 {
				snap.Metrics = values
			}
		}
	}
	return snap
}
