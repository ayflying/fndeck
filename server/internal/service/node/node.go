// Package node 实现异构节点池管理、Agent 接入凭据签发、可见性校验与心跳状态同步。
package node

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/alert"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/policy"
	"github.com/ayflying/fndeck/server/internal/service/resourcehistory"
	"github.com/ayflying/fndeck/server/internal/service/workspace"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// Service 提供节点池与节点生命周期管理能力。
type Service struct {
	wsSvc *workspace.Service
	hub   *tunnel.Hub
}

// New 创建节点服务实例（默认绑定全局隧道 Hub）。
func New() *Service {
	return &Service{
		wsSvc: workspace.New(),
		hub:   tunnel.DefaultHub(),
	}
}

// UpsertPool 创建或更新异构节点池及其多租户可见策略（仅平台 super_admin 可操作）。
func (s *Service) UpsertPool(ctx context.Context, req *v1.UpsertPoolReq) (*v1.UpsertPoolRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !authUser.IsSuperAdmin() || !authUser.HasScope(consts.ScopeAdminWrite) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可管理节点池")
	}

	var (
		slug          = strings.ToLower(strings.TrimSpace(req.Slug))
		name          = strings.TrimSpace(req.Name)
		allowedWs     = req.AllowedWorkspaces
		defaultLimits = strings.TrimSpace(req.DefaultLimitsJson)
	)
	if allowedWs == nil {
		allowedWs = []int64{}
	}
	if defaultLimits == "" {
		defaultLimits = `{"cpu_cores":0.5,"memory_mb":256,"max_scale":5,"timeout_sec":30}`
	}
	allowedBytes, err := json.Marshal(allowedWs)
	if err != nil {
		return nil, gerror.Wrap(err, "序列化白名单空间失败")
	}

	var existing *entity.NodePools
	if req.Id > 0 {
		err = dao.NodePools.Ctx(ctx).Where(do.NodePools{Id: req.Id}).Scan(&existing)
		if err != nil {
			return nil, gerror.Wrap(err, "查询节点池失败")
		}
		if existing == nil {
			return nil, gerror.NewCode(gcode.CodeNotFound, "目标计算节点池不存在")
		}
		// 若修改了 slug，校验新标识不被其他池占用
		if existing.Slug != slug {
			var conflict *entity.NodePools
			if cErr := dao.NodePools.Ctx(ctx).Where(do.NodePools{Slug: slug}).Scan(&conflict); cErr != nil {
				return nil, gerror.Wrap(cErr, "校验节点池标识唯一性失败")
			}
			if conflict != nil && conflict.Id != existing.Id {
				return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "节点池标识 %q 已被其他节点池使用，请更换", slug)
			}
		}
		// 池内已存在节点或应用时，禁止更改底层驱动类型避免调度失配
		if existing.DriverType != req.DriverType {
			nodeCount, _ := dao.Nodes.Ctx(ctx).Where(do.Nodes{PoolId: existing.Id}).Count()
			appCount, _ := dao.Apps.Ctx(ctx).Where(do.Apps{PoolId: existing.Id}).Count()
			if nodeCount > 0 || appCount > 0 {
				return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "该节点池已有 %d 台节点、%d 个应用，不支持直接切换底层驱动类型", nodeCount, appCount)
			}
		}
	} else {
		err = dao.NodePools.Ctx(ctx).Where(do.NodePools{Slug: slug}).Scan(&existing)
		if err != nil {
			return nil, gerror.Wrap(err, "查询节点池失败")
		}
	}

	var poolId int64
	if existing == nil {
		poolId, err = dao.NodePools.Ctx(ctx).Data(do.NodePools{
			Slug:               slug,
			Name:               name,
			DriverType:         req.DriverType,
			Visibility:         req.Visibility,
			AllowedWorkspaces:  string(allowedBytes),
			DefaultLimitsJson:  defaultLimits,
			DefaultPgPoolId:    req.DefaultPgPoolId,
			DefaultRedisPoolId: req.DefaultRedisPoolId,
		}).InsertAndGetId()
	} else {
		poolId = existing.Id
		_, err = dao.NodePools.Ctx(ctx).
			Where(do.NodePools{Id: existing.Id}).
			Data(do.NodePools{
				Slug:               slug,
				Name:               name,
				DriverType:         req.DriverType,
				Visibility:         req.Visibility,
				AllowedWorkspaces:  string(allowedBytes),
				DefaultLimitsJson:  defaultLimits,
				DefaultPgPoolId:    req.DefaultPgPoolId,
				DefaultRedisPoolId: req.DefaultRedisPoolId,
			}).Update()
	}
	if err != nil {
		return nil, gerror.Wrap(err, "保存节点池配置失败")
	}

	audit.Record(ctx, "pool.upsert", "pool", slug, map[string]any{
		"name":        name,
		"driver_type": req.DriverType,
		"visibility":  req.Visibility,
	})

	return &v1.UpsertPoolRes{
		Pool: v1.NodePoolItem{
			Id:                 poolId,
			Slug:               slug,
			Name:               name,
			DriverType:         req.DriverType,
			Visibility:         req.Visibility,
			AllowedWorkspaces:  allowedWs,
			DefaultPgPoolId:    req.DefaultPgPoolId,
			DefaultRedisPoolId: req.DefaultRedisPoolId,
		},
	}, nil
}

// DeletePool 删除空的异构计算节点池（仅平台 super_admin 可操作；池下仍有节点或绑定应用时拒绝）。
func (s *Service) DeletePool(ctx context.Context, poolID int64) (*v1.DeletePoolRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !authUser.IsSuperAdmin() || !authUser.HasScope(consts.ScopeAdminWrite) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可删除节点池")
	}
	var pool *entity.NodePools
	if err = dao.NodePools.Ctx(ctx).Where(do.NodePools{Id: poolID}).Scan(&pool); err != nil {
		return nil, gerror.Wrap(err, "查询节点池失败")
	}
	if pool == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "节点池不存在")
	}
	nodeCount, err := dao.Nodes.Ctx(ctx).Where(do.Nodes{PoolId: pool.Id}).Count()
	if err != nil {
		return nil, gerror.Wrap(err, "校验节点池成员数失败")
	}
	if nodeCount > 0 {
		return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "该计算池下仍有 %d 台计算节点，请先将节点迁移到其他池或移除后再删除", nodeCount)
	}
	appCount, err := dao.Apps.Ctx(ctx).Where(do.Apps{PoolId: pool.Id}).Count()
	if err != nil {
		return nil, gerror.Wrap(err, "校验节点池绑定应用失败")
	}
	if appCount > 0 {
		return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "该计算池仍绑定 %d 个应用，请先迁移或删除相关应用后再删除", appCount)
	}
	if _, err = dao.NodePools.Ctx(ctx).Where(do.NodePools{Id: pool.Id}).Delete(); err != nil {
		return nil, gerror.Wrap(err, "删除计算节点池失败")
	}
	audit.Record(ctx, "pool.delete", "pool", pool.Slug, map[string]any{
		"pool_id": pool.Id,
		"name":    pool.Name,
	})
	return &v1.DeletePoolRes{Deleted: true}, nil
}

// IssueBootstrapToken 为目标节点池签发新的 Agent 唯一标识与持久认证令牌。
func (s *Service) IssueBootstrapToken(ctx context.Context, req *v1.IssueBootstrapTokenReq) (*v1.IssueBootstrapTokenRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !authUser.IsSuperAdmin() || !authUser.HasScope(consts.ScopeAdminWrite) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可签发节点接入令牌")
	}

	var pool *entity.NodePools
	err = dao.NodePools.Ctx(ctx).Where(do.NodePools{Slug: strings.TrimSpace(req.PoolSlug)}).Scan(&pool)
	if err != nil {
		return nil, gerror.Wrap(err, "查询目标节点池失败")
	}
	if pool == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标节点池不存在")
	}

	nodeUID, err := crypto.GenerateRandomToken("node-", 8)
	if err != nil {
		return nil, err
	}
	agentToken, err := crypto.GenerateRandomToken("fna_", 32)
	if err != nil {
		return nil, err
	}

	_, err = dao.Nodes.Ctx(ctx).Data(do.Nodes{
		NodeUid:          nodeUID,
		PoolId:           pool.Id,
		Name:             strings.TrimSpace(req.NodeName),
		DriverType:       pool.DriverType,
		Arch:             strings.TrimSpace(req.Arch),
		AgentTokenHash:   crypto.SHA256Hex(agentToken),
		DirectIngressUrl: strings.TrimSpace(req.DirectIngressUrl),
		Status:           consts.NodeStatusOffline,
	}).Insert()
	if err != nil {
		return nil, gerror.Wrap(err, "登记节点信息失败")
	}
	// 节点首次连接成功前以 AES-256-GCM 加密暂存接入令牌，方便超管在未上线前随时再次查看编排配置
	_ = savePendingBootstrapToken(ctx, nodeUID, agentToken, authUser.UserId)

	audit.Record(ctx, "node.bootstrap_token", "node", nodeUID, map[string]any{
		"pool_slug": req.PoolSlug,
		"node_name": strings.TrimSpace(req.NodeName),
	})

	return &v1.IssueBootstrapTokenRes{
		NodeUid:     nodeUID,
		AgentToken:  agentToken,
		DriverType:  pool.DriverType,
		ConnectPath: "/agent/connect",
	}, nil
}

// List 返回当前用户/工作空间有权调度的节点池及其下属节点状态。
func (s *Service) List(ctx context.Context, req *v1.ListReq) (*v1.ListRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !authUser.HasScope(consts.ScopeNodesRead) && !authUser.HasScope(consts.ScopeAppsRead) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前访问令牌缺少节点查看权限")
	}

	var filterWorkspaceId int64
	if wsSlug := strings.TrimSpace(req.WorkspaceSlug); wsSlug != "" {
		ws, _, wsErr := s.wsSvc.RequireWorkspaceRole(ctx, wsSlug, consts.WorkspaceRoleViewer, "")
		if wsErr != nil {
			return nil, wsErr
		}
		filterWorkspaceId = ws.Id
	}

	var allPools []*entity.NodePools
	if err = dao.NodePools.Ctx(ctx).OrderAsc(dao.NodePools.Columns().Id).Scan(&allPools); err != nil {
		return nil, gerror.Wrap(err, "查询节点池列表失败")
	}

	var groupAllowedPools map[int64]bool
	if !authUser.IsSuperAdmin() {
		if effPolicy, pErr := policy.ResolveUserPolicy(ctx, authUser.UserId); pErr == nil && effPolicy != nil {
			groupAllowedPools = effPolicy.AllowedPoolIDs
		}
	}

	var (
		visiblePools = make([]v1.NodePoolItem, 0)
		poolSlugMap  = make(map[int64]string)
		poolIdxMap   = make(map[int64]int)
	)
	for _, p := range allPools {
		if !CanAccessPoolWithGroup(authUser, p, filterWorkspaceId, groupAllowedPools) {
			continue
		}
		var allowed []int64
		_ = json.Unmarshal([]byte(p.AllowedWorkspaces), &allowed)
		if allowed == nil {
			allowed = []int64{}
		}
		poolIdxMap[p.Id] = len(visiblePools)
		poolSlugMap[p.Id] = p.Slug
		visiblePools = append(visiblePools, v1.NodePoolItem{
			Id:                 p.Id,
			Slug:               p.Slug,
			Name:               p.Name,
			DriverType:         p.DriverType,
			Visibility:         p.Visibility,
			AllowedWorkspaces:  allowed,
			DefaultPgPoolId:    p.DefaultPgPoolId,
			DefaultRedisPoolId: p.DefaultRedisPoolId,
		})
	}

	var allNodes []*entity.Nodes
	if err = dao.Nodes.Ctx(ctx).OrderAsc(dao.Nodes.Columns().Id).Scan(&allNodes); err != nil {
		return nil, gerror.Wrap(err, "查询节点列表失败")
	}

	nodeItems := make([]v1.NodeItem, 0)
	for _, n := range allNodes {
		poolIdx, visible := poolIdxMap[n.PoolId]
		if !visible {
			continue
		}
		status := n.Status
		if s.hub.IsOnline(n.NodeUid) {
			status = consts.NodeStatusOnline
		}
		visiblePools[poolIdx].TotalNodes++
		if status == consts.NodeStatusOnline {
			visiblePools[poolIdx].OnlineNodes++
		}
		nodeItems = append(nodeItems, s.buildNodeItem(n, poolSlugMap[n.PoolId], status))
	}

	return &v1.ListRes{
		Pools: visiblePools,
		Nodes: nodeItems,
	}, nil
}

// CanAccessPool 判断指定用户与工作空间是否有权使用该节点池（兼容旧调用方）。
func CanAccessPool(authUser *bizctx.AuthUser, pool *entity.NodePools, workspaceId int64) bool {
	return CanAccessPoolWithGroup(authUser, pool, workspaceId, nil)
}

// CanAccessPoolWithGroup 综合节点池可见性、工作空间白名单与用户组显式授权池集合判定访问权限。
// 安全红线：普通用户绝不能调度到未授权的 admin_only 或私有节点池。
func CanAccessPoolWithGroup(authUser *bizctx.AuthUser, pool *entity.NodePools, workspaceId int64, groupAllowedPools map[int64]bool) bool {
	if pool == nil || authUser == nil {
		return false
	}
	if authUser.IsSuperAdmin() {
		return true
	}
	// 平台超管在用户组中显式勾选授权该节点池时允许调度
	if len(groupAllowedPools) > 0 && groupAllowedPools[pool.Id] {
		return true
	}
	switch pool.Visibility {
	case consts.PoolVisibilityPublic:
		return true
	case consts.PoolVisibilityWhitelist:
		if workspaceId <= 0 {
			return false
		}
		var allowed []int64
		_ = json.Unmarshal([]byte(pool.AllowedWorkspaces), &allowed)
		for _, id := range allowed {
			if id == workspaceId {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// DeleteNode 超管移除已废弃或离线计算节点（若仍有应用绑定该节点则拒绝并提示先迁移）。
func (s *Service) DeleteNode(ctx context.Context, nodeID int64) error {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return err
	}
	if !authUser.IsSuperAdmin() || !authUser.HasScope(consts.ScopeAdminWrite) {
		return gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可移除节点")
	}

	var target *entity.Nodes
	if err = dao.Nodes.Ctx(ctx).Where(do.Nodes{Id: nodeID}).Scan(&target); err != nil {
		return gerror.Wrap(err, "查询节点失败")
	}
	if target == nil {
		return gerror.NewCode(gcode.CodeNotFound, "节点不存在")
	}
	boundApps, err := dao.Apps.Ctx(ctx).Where(do.Apps{AssignedNodeId: target.Id}).Count()
	if err != nil {
		return gerror.Wrap(err, "校验节点绑定应用失败")
	}
	if boundApps > 0 {
		return gerror.NewCodef(gcode.CodeBusinessValidationFailed, "该节点上仍绑定 %d 个应用，请先将应用迁移至其他节点池或删除后再移除节点", boundApps)
	}
	if _, err = dao.Nodes.Ctx(ctx).Where(do.Nodes{Id: target.Id}).Delete(); err != nil {
		return gerror.Wrap(err, "删除节点失败")
	}
	clearPendingBootstrapToken(ctx, target.NodeUid)
	audit.Record(ctx, "node.delete", "node", target.NodeUid, map[string]any{
		"node_id":   target.Id,
		"node_name": target.Name,
		"pool_id":   target.PoolId,
	})
	return nil
}

// VerifyAgentCredentials 供隧道 Hub 握手回调使用，校验 Agent 身份与令牌哈希。
func (s *Service) VerifyAgentCredentials(ctx context.Context, nodeUID, agentToken string) error {
	var n *entity.Nodes
	err := dao.Nodes.Ctx(ctx).Where(do.Nodes{NodeUid: nodeUID}).Scan(&n)
	if err != nil {
		return gerror.Wrap(err, "校验节点身份失败")
	}
	if n == nil || n.AgentTokenHash != crypto.SHA256Hex(agentToken) {
		return gerror.NewCode(gcode.CodeNotAuthorized, "节点标识或认证令牌无效")
	}
	return nil
}

// OnAgentHeartbeat 同步更新节点的在线状态、架构、指标与心跳时间。
func (s *Service) OnAgentHeartbeat(ctx context.Context, nodeUID string, hb tunnel.HeartbeatPayload) {
	now := gtime.Now()
	data := do.Nodes{
		Status:          consts.NodeStatusOnline,
		LastHeartbeatAt: now,
		// 无指标的心跳也要清空旧快照，避免旧值被误认为本次采样。
		MetricsJson: "{}",
	}
	if hb.Arch != "" {
		data.Arch = hb.Arch
	}
	if len(hb.Metrics) > 0 {
		if raw, err := json.Marshal(hb.Metrics); err == nil {
			data.MetricsJson = string(raw)
		}
	}
	result, err := dao.Nodes.Ctx(ctx).Where(do.Nodes{NodeUid: nodeUID}).Data(data).Update()
	if err == nil {
		// 节点首次成功上报心跳后立即清理暂存令牌密文，杜绝已上线凭据二次回显
		clearPendingBootstrapToken(ctx, nodeUID)
		if len(hb.Metrics) > 0 {
			if n, err := result.RowsAffected(); err == nil && n > 0 {
				resourcehistory.Record(nodeUID, now.Unix(), hb.Metrics)
			}
		}
	}
}

// OnAgentDisconnect 在 Agent 断开长连接时将其标记为 offline，并异步派发节点掉线告警。
func (s *Service) OnAgentDisconnect(ctx context.Context, nodeUID string) {
	_, _ = dao.Nodes.Ctx(ctx).
		Where(do.Nodes{NodeUid: nodeUID}).
		Data(do.Nodes{Status: consts.NodeStatusOffline}).
		Update()
	alert.DispatchAsync(alert.EventPayload{
		UserID:     0,
		EventType:  alert.EventNodeOffline,
		Severity:   alert.SeverityCritical,
		Title:      fmt.Sprintf("计算节点 %s 已离线断开", nodeUID),
		Content:    fmt.Sprintf("节点代理（node_uid=%s）与 Hub 加密长连接已断开，请检查目标宿主机网络或 Agent 容器状态。", nodeUID),
		ResourceID: "node:" + nodeUID,
	})
}

// SelectOnlineNode 在目标节点池中按负载均衡策略选择一个最优在线节点。
func (s *Service) SelectOnlineNode(ctx context.Context, poolId int64) (*entity.Nodes, error) {
	return s.SelectBestOnlineNode(ctx, poolId, 0, false)
}
