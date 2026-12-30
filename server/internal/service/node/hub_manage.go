package node

import (
	"context"
	"fmt"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/autoupdate"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
)

// ToHubInstanceItem 统一将 autoupdate.HubInstanceInfo 转换为接口视图结构，避免多个接口重复拼装。
func ToHubInstanceItem(inst autoupdate.HubInstanceInfo) v1.HubInstanceItem {
	status := "online"
	if !inst.Online {
		status = "offline"
	} else if inst.Draining {
		status = "draining"
	}
	role := strings.TrimSpace(inst.Role)
	if role == "" {
		role = "all"
	}
	return v1.HubInstanceItem{
		Id:                inst.ID,
		Hostname:          inst.Hostname,
		SystemHostname:    inst.SystemHostname,
		Region:            inst.Region,
		Note:              inst.Note,
		PeerUrl:           inst.PeerURL,
		PeerUrls:          inst.PeerURLs,
		Role:              role,
		Version:           inst.Version,
		Commit:            inst.Commit,
		UpdateAvailable:   inst.UpdateAvailable,
		Status:            status,
		Online:            inst.Online,
		Draining:          inst.Draining,
		IsCurrent:         inst.IsCurrent,
		ConnectedAgents:   inst.ConnectedAgents,
		ConnectedGateways: inst.ConnectedGateways,
		StartedAt:         inst.StartedAt,
		UpdatedAt:         inst.UpdatedAt,
	}
}

func requireSuperAdminForHub(ctx context.Context, requireWrite bool) (*bizctx.AuthUser, error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !u.IsSuperAdmin() {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可管理 Hub 控制面节点")
	}
	if requireWrite && !u.HasScope(consts.ScopeAdminWrite) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前令牌缺少 admin:write 权限")
	}
	return u, nil
}

func findHubInstance(instances []autoupdate.HubInstanceInfo, rawID string) (autoupdate.HubInstanceInfo, bool) {
	norm := autoupdate.NormalizeHubID(rawID)
	for _, inst := range instances {
		if autoupdate.NormalizeHubID(inst.ID) == norm {
			return inst, true
		}
	}
	return autoupdate.HubInstanceInfo{}, false
}

// GetHubDetail 返回单个 Hub 控制面节点的运行详情、最新版本基准及直连算力节点/边缘网关清单。
func (s *Service) GetHubDetail(ctx context.Context, req *v1.GetHubDetailReq) (*v1.GetHubDetailRes, error) {
	if _, err := requireSuperAdminForHub(ctx, false); err != nil {
		return nil, err
	}
	consensus := autoupdate.SnapshotHubCluster(ctx)
	target, ok := findHubInstance(consensus.Instances, req.Id)
	if !ok {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标 Hub 节点不存在或已从集群心跳窗过期")
	}

	return &v1.GetHubDetailRes{
		HubVersion:        consts.CurrentVersion(),
		HubBuildCommit:    consts.CurrentBuildCommit(),
		HubLatestVersion:  consensus.LatestVersion,
		HubLatestCommit:   consensus.LatestCommit,
		HubClusterMode:    consensus.ClusterMode,
		HubClusterReady:   consensus.Ready,
		HubClusterMessage: consensus.Message,
		Hub:               ToHubInstanceItem(target),
		ConnectedAgents:   loadHubConnectedAgents(ctx, target.AgentUIDs),
		ConnectedGateways: loadHubConnectedGateways(ctx, target.GatewayUIDs),
	}, nil
}

// UpdateHub 编辑 Hub 控制面节点的自定义主机名、所属地域与备注，持久化并热广播至全集群。
func (s *Service) UpdateHub(ctx context.Context, req *v1.UpdateHubReq) (*v1.UpdateHubRes, error) {
	u, err := requireSuperAdminForHub(ctx, true)
	if err != nil {
		return nil, err
	}
	consensus := autoupdate.SnapshotHubCluster(ctx)
	target, ok := findHubInstance(consensus.Instances, req.Id)
	if !ok {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标 Hub 节点不存在或已从集群心跳窗过期")
	}

	if _, err = sysconfig.New().UpsertHubNodeMeta(ctx, u.UserId, target.ID, func(meta *autoupdate.HubNodeMeta) {
		meta.DisplayHostname = strings.TrimSpace(req.Hostname)
		meta.Region = strings.TrimSpace(req.Region)
		meta.Note = strings.TrimSpace(req.Note)
	}); err != nil {
		return nil, err
	}

	audit.Record(ctx, "hub.update", "hub", target.ID, map[string]any{
		"hostname": strings.TrimSpace(req.Hostname),
		"region":   strings.TrimSpace(req.Region),
		"note":     strings.TrimSpace(req.Note),
	})

	refreshed := autoupdate.SnapshotHubCluster(ctx)
	updated, found := findHubInstance(refreshed.Instances, target.ID)
	if !found {
		updated = target
	}
	return &v1.UpdateHubRes{Hub: ToHubInstanceItem(updated)}, nil
}

// DrainHub 切换指定 Hub 控制面节点的排空维护状态（/health 返回 503，方便前置反代平滑摘流）。
func (s *Service) DrainHub(ctx context.Context, req *v1.DrainHubReq) (*v1.DrainHubRes, error) {
	u, err := requireSuperAdminForHub(ctx, true)
	if err != nil {
		return nil, err
	}
	consensus := autoupdate.SnapshotHubCluster(ctx)
	target, ok := findHubInstance(consensus.Instances, req.Id)
	if !ok {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标 Hub 节点不存在或已从集群心跳窗过期")
	}

	if _, err = sysconfig.New().UpsertHubNodeMeta(ctx, u.UserId, target.ID, func(meta *autoupdate.HubNodeMeta) {
		meta.Draining = req.Draining
	}); err != nil {
		return nil, err
	}

	audit.Record(ctx, "hub.drain", "hub", target.ID, map[string]any{
		"draining": req.Draining,
	})

	refreshed := autoupdate.SnapshotHubCluster(ctx)
	updated, found := findHubInstance(refreshed.Instances, target.ID)
	if !found {
		updated = target
		updated.Draining = req.Draining
	}
	displayName := updated.Hostname
	if displayName == "" {
		displayName = updated.ID
	}
	msg := fmt.Sprintf("已恢复 Hub「%s」正常对外服务（/health 返回 200）", displayName)
	if req.Draining {
		msg = fmt.Sprintf("已将 Hub「%s」设为排空维护态（/health 返回 503，便于上游反代摘流）", displayName)
	}
	return &v1.DrainHubRes{
		Hub:     ToHubInstanceItem(updated),
		Message: msg,
	}, nil
}

// DeleteHub 删除已下线或离线的 Hub 控制面节点记录（清理 Redis 成员键与持久化元数据）。
func (s *Service) DeleteHub(ctx context.Context, req *v1.DeleteHubReq) (*v1.DeleteHubRes, error) {
	u, err := requireSuperAdminForHub(ctx, true)
	if err != nil {
		return nil, err
	}
	consensus := autoupdate.SnapshotHubCluster(ctx)
	target, ok := findHubInstance(consensus.Instances, req.Id)
	if !ok {
		// 即使 Redis 中已自然过期，也允许兜底清理残留元数据
		_ = sysconfig.New().DeleteHubNodeMeta(ctx, u.UserId, req.Id)
		return &v1.DeleteHubRes{Deleted: true, Message: "已清理该 Hub 节点残留记录"}, nil
	}
	if target.IsCurrent {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "不能删除当前正在响应请求的 Hub 实例，请先停止该副本或切换至其他 Hub 后再删除")
	}
	if target.Online {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "目标 Hub 副本当前仍在线心跳中，请先排空并停止该 Hub 容器后再删除记录")
	}

	if err = autoupdate.DeleteHubInstanceFromRedis(ctx, target.ID); err != nil {
		return nil, err
	}
	if err = sysconfig.New().DeleteHubNodeMeta(ctx, u.UserId, target.ID); err != nil {
		return nil, err
	}

	audit.Record(ctx, "hub.delete", "hub", target.ID, map[string]any{
		"hostname": target.Hostname,
	})
	return &v1.DeleteHubRes{
		Deleted: true,
		Message: fmt.Sprintf("已移除离线 Hub 节点「%s」", firstNonEmpty(target.Hostname, target.ID)),
	}, nil
}

func loadHubConnectedAgents(ctx context.Context, agentUIDs []string) []v1.HubConnectedAgentItem {
	if len(agentUIDs) == 0 {
		return []v1.HubConnectedAgentItem{}
	}
	var rows []*entity.Nodes
	_ = dao.Nodes.Ctx(ctx).WhereIn(dao.Nodes.Columns().NodeUid, agentUIDs).Scan(&rows)
	poolIDs := make([]int64, 0, len(rows))
	seenPool := make(map[int64]bool, len(rows))
	byUID := make(map[string]*entity.Nodes, len(rows))
	for _, n := range rows {
		byUID[n.NodeUid] = n
		if n.PoolId > 0 && !seenPool[n.PoolId] {
			seenPool[n.PoolId] = true
			poolIDs = append(poolIDs, n.PoolId)
		}
	}
	poolSlug := make(map[int64]string, len(poolIDs))
	if len(poolIDs) > 0 {
		var pools []*entity.NodePools
		if dao.NodePools.Ctx(ctx).WhereIn(dao.NodePools.Columns().Id, poolIDs).Scan(&pools) == nil {
			for _, p := range pools {
				poolSlug[p.Id] = p.Slug
			}
		}
	}
	out := make([]v1.HubConnectedAgentItem, 0, len(agentUIDs))
	for _, uid := range agentUIDs {
		u := strings.TrimSpace(uid)
		if u == "" {
			continue
		}
		if n, ok := byUID[u]; ok {
			out = append(out, v1.HubConnectedAgentItem{
				NodeId:   n.Id,
				NodeUid:  n.NodeUid,
				Name:     n.Name,
				PoolSlug: poolSlug[n.PoolId],
				Region:   n.Region,
				Status:   firstNonEmpty(n.Status, consts.NodeStatusOnline),
				Arch:     n.Arch,
			})
		} else {
			out = append(out, v1.HubConnectedAgentItem{
				NodeUid: u,
				Name:    u,
				Status:  consts.NodeStatusOnline,
			})
		}
	}
	return out
}

func loadHubConnectedGateways(ctx context.Context, gwUIDs []string) []v1.HubConnectedGatewayItem {
	if len(gwUIDs) == 0 {
		return []v1.HubConnectedGatewayItem{}
	}
	var rows []*entity.EdgeGateways
	_ = dao.EdgeGateways.Ctx(ctx).WhereIn(dao.EdgeGateways.Columns().GatewayUid, gwUIDs).Scan(&rows)
	byUID := make(map[string]*entity.EdgeGateways, len(rows))
	for _, gw := range rows {
		byUID[gw.GatewayUid] = gw
	}
	out := make([]v1.HubConnectedGatewayItem, 0, len(gwUIDs))
	for _, uid := range gwUIDs {
		u := strings.TrimSpace(uid)
		if u == "" {
			continue
		}
		if gw, ok := byUID[u]; ok {
			out = append(out, v1.HubConnectedGatewayItem{
				GatewayId:  gw.Id,
				GatewayUid: gw.GatewayUid,
				Name:       gw.Name,
				Region:     gw.Region,
				Status:     firstNonEmpty(gw.Status, consts.GatewayStatusOnline),
				Version:    gw.Version,
			})
		} else {
			out = append(out, v1.HubConnectedGatewayItem{
				GatewayUid: u,
				Name:       u,
				Status:     consts.GatewayStatusOnline,
			})
		}
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
