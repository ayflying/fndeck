package node

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/selfupdate"
	"github.com/ayflying/fndeck/server/internal/service/autoupdate"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/policy"
	"github.com/ayflying/fndeck/server/internal/service/resourcehistory"
)

// DetailNode 返回指定算力节点的完整运行信息、实时宿主机指标、历史资源趋势与托管应用列表。
func (s *Service) DetailNode(ctx context.Context, req *v1.DetailNodeReq) (*v1.DetailNodeRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !authUser.IsSuperAdmin() {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可查看算力节点详情")
	}
	if !authUser.HasScope(consts.ScopeNodesRead) && !authUser.HasScope(consts.ScopeAppsRead) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前令牌缺少查看算力节点详情权限")
	}

	var target *entity.Nodes
	if err = dao.Nodes.Ctx(ctx).Where(do.Nodes{Id: req.Id}).Scan(&target); err != nil || target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "算力节点不存在")
	}
	var pool *entity.NodePools
	if err = dao.NodePools.Ctx(ctx).Where(do.NodePools{Id: target.PoolId}).Scan(&pool); err != nil || pool == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "归属节点池不存在")
	}

	var groupAllowedPools map[int64]bool
	if !authUser.IsSuperAdmin() {
		if effPolicy, pErr := policy.ResolveUserPolicy(ctx, authUser.UserId); pErr == nil && effPolicy != nil {
			groupAllowedPools = effPolicy.AllowedPoolIDs
		}
	}
	if !CanAccessPoolWithGroup(authUser, pool, 0, groupAllowedPools) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前账号无权查看该算力节点详情")
	}

	tunnelAlive := s.hub.IsOnline(target.NodeUid)
	status := resolveNodeEffectiveStatus(target.Status, tunnelAlive)

	metrics := parseNodeMetricsMap(target.MetricsJson)
	minutes := req.Minutes
	if minutes <= 0 {
		minutes = 60
	}
	if minutes > 1440 {
		minutes = 1440
	}
	rawHist := resourcehistory.Read(ctx, target.NodeUid, minutes)
	history := make([]v1.NodeMetricPoint, 0, len(rawHist))
	for _, pt := range rawHist {
		history = append(history, v1.NodeMetricPoint{
			Time:    pt.Time,
			Metrics: pt.Metrics,
		})
	}

	// 查询归属该节点池的应用，并标注当前算力节点是否已实际托管该应用
	var apps []*entity.Apps
	_ = dao.Apps.Ctx(ctx).Where(do.Apps{PoolId: pool.Id}).OrderAsc(dao.Apps.Columns().Id).Scan(&apps)
	wsSlugMap := make(map[int64]string)
	if len(apps) > 0 {
		wsIDs := make([]int64, 0, len(apps))
		seen := make(map[int64]bool)
		for _, a := range apps {
			if !seen[a.WorkspaceId] {
				seen[a.WorkspaceId] = true
				wsIDs = append(wsIDs, a.WorkspaceId)
			}
		}
		var wss []*entity.Workspaces
		if dao.Workspaces.Ctx(ctx).WhereIn(dao.Workspaces.Columns().Id, wsIDs).Scan(&wss) == nil {
			for _, w := range wss {
				wsSlugMap[w.Id] = w.Slug
			}
		}
	}

	// 查询绑定/部署在当前节点的 app_deployments 集合，准确反映托管关系（含重启后未唤醒与未发版应用）
	depAppSet := make(map[int64]bool)
	var nodeDeps []*entity.AppDeployments
	if dao.AppDeployments.Ctx(ctx).Where(do.AppDeployments{NodeId: target.Id}).Scan(&nodeDeps) == nil {
		for _, d := range nodeDeps {
			depAppSet[d.AppId] = true
		}
	}

	hostedApps := make([]v1.NodeHostedAppItem, 0, len(apps))
	for _, a := range apps {
		hosted := a.AssignedNodeId == target.Id || depAppSet[a.Id] || s.hub.IsAppHostedOnNode(target.NodeUid, a.Id)
		hostedApps = append(hostedApps, v1.NodeHostedAppItem{
			AppId:         a.Id,
			WorkspaceSlug: wsSlugMap[a.WorkspaceId],
			AppSlug:       a.Slug,
			Mode:          a.Mode,
			Status:        a.Status,
			HostedOnNode:  hosted,
			Replicas:      s.hub.GetAppReplicas(a.Id),
		})
	}

	var allowed []int64
	_ = json.Unmarshal([]byte(pool.AllowedWorkspaces), &allowed)
	if allowed == nil {
		allowed = []int64{}
	}
	// 统计同池节点数（排空中节点不计入可调度在线节点数）
	var poolNodes []*entity.Nodes
	_ = dao.Nodes.Ctx(ctx).Where(do.Nodes{PoolId: pool.Id}).Scan(&poolNodes)
	onlineCount := 0
	for _, pn := range poolNodes {
		if resolveNodeEffectiveStatus(pn.Status, s.hub.IsOnline(pn.NodeUid)) == consts.NodeStatusOnline {
			onlineCount++
		}
	}

	return &v1.DetailNodeRes{
		HubVersion:     consts.CurrentVersion(),
		HubBuildCommit: consts.CurrentBuildCommit(),
		Node:           s.buildNodeItem(target, pool.Slug, status),
		Pool: v1.NodePoolItem{
			Id:                 pool.Id,
			Slug:               pool.Slug,
			Name:               pool.Name,
			DriverType:         pool.DriverType,
			Visibility:         pool.Visibility,
			AllowedWorkspaces:  allowed,
			DefaultPgPoolId:    pool.DefaultPgPoolId,
			DefaultRedisPoolId: pool.DefaultRedisPoolId,
			OnlineNodes:        onlineCount,
			TotalNodes:         len(poolNodes),
		},
		Metrics:     metrics,
		History:     history,
		HostedApps:  hostedApps,
		TunnelAlive: tunnelAlive,
	}, nil
}

// buildNodeItem 统一拼装算力节点列表/详情概览，附带最近一次心跳的 CPU/内存/磁盘百分比、Agent 版本及自更新状态。
func (s *Service) buildNodeItem(n *entity.Nodes, poolSlug, status string) v1.NodeItem {
	lastHB := ""
	if n.LastHeartbeatAt != nil && !n.LastHeartbeatAt.IsZero() {
		lastHB = n.LastHeartbeatAt.Time.Format(time.RFC3339)
	}
	metrics := parseNodeMetricsMap(n.MetricsJson)
	persisted := autoupdate.ParseMetaFromJSON(n.MetricsJson)

	agentVer := persisted.Version
	buildCommit := persisted.BuildCommit
	runningImage := persisted.RunningImage
	selfCapable := persisted.SelfUpdateCapable
	selfMethod := persisted.SelfUpdateMethod
	selfHint := persisted.SelfUpdateHint

	if rtMeta, ok := s.hub.AgentMeta(n.NodeUid); ok {
		if rtMeta.AgentVersion != "" {
			agentVer = rtMeta.AgentVersion
		}
		if rtMeta.BuildCommit != "" {
			buildCommit = rtMeta.BuildCommit
		}
		if rtMeta.RunningImage != "" {
			runningImage = rtMeta.RunningImage
		}
		if rtMeta.SelfUpdateMethod != "" || rtMeta.SelfUpdateCapable || rtMeta.SelfUpdateHint != "" {
			selfCapable = rtMeta.SelfUpdateCapable
			selfMethod = rtMeta.SelfUpdateMethod
			selfHint = rtMeta.SelfUpdateHint
		}
	}
	tunnelAlive := s.hub.IsOnline(n.NodeUid)
	if (status == consts.NodeStatusOnline || tunnelAlive) && agentVer == "" && selfHint == "" {
		selfHint = "旧版 Agent 尚未上报版本号，请先在宿主机手动拉取一次最新镜像以开启在线与自动更新"
	}

	updateAvailable := false
	if status == consts.NodeStatusOnline || tunnelAlive {
		updateAvailable = selfupdate.NeedsUpdate(agentVer, buildCommit, consts.CurrentVersion(), consts.CurrentBuildCommit())
	}
	st := autoupdate.SnapshotNodeStatus(n.NodeUid, agentVer, buildCommit)

	return v1.NodeItem{
		Id:                n.Id,
		NodeUid:           n.NodeUid,
		PoolId:            n.PoolId,
		PoolSlug:          poolSlug,
		Name:              n.Name,
		Region:            n.Region,
		DriverType:        n.DriverType,
		DirectIngressUrl:  n.DirectIngressUrl,
		Status:            status,
		Draining:          n.Status == consts.NodeStatusDraining,
		TunnelAlive:       tunnelAlive,
		Arch:              n.Arch,
		ClientIp:          s.hub.ClientIP(n.NodeUid),
		HostIps:           s.hub.HostIPs(n.NodeUid),
		CpuPercent:        metricOrNeg1(metrics, "cpu_percent"),
		MemPercent:        metricOrNeg1(metrics, "mem_percent"),
		DiskPercent:       metricOrNeg1(metrics, "disk_percent"),
		LastHeartbeatAt:   lastHB,
		AgentVersion:      agentVer,
		BuildCommit:       buildCommit,
		RunningImage:      runningImage,
		SelfUpdateCapable: selfCapable,
		SelfUpdateMethod:  selfMethod,
		SelfUpdateHint:    selfHint,
		UpdateAvailable:   updateAvailable,
		UpdateStatus:      st.Status,
		UpdateMessage:     st.Message,
	}
}

func parseNodeMetricsMap(raw string) map[string]float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return map[string]float64{}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return map[string]float64{}
	}
	return resourcehistory.Clean(m)
}

func metricOrNeg1(m map[string]float64, key string) float64 {
	v, ok := m[key]
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
		return -1
	}
	return math.Round(v*10) / 10
}
