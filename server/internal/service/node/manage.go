package node

import (
	"context"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const pendingBootstrapKeyPrefix = "node_boot:"

func pendingBootstrapKey(nodeUID string) string {
	return pendingBootstrapKeyPrefix + strings.TrimSpace(nodeUID)
}

// savePendingBootstrapToken 将尚未接入节点的明文令牌以 AES-256-GCM 加密暂存到 system_settings，
// 便于超管在 Agent 首次成功连接前多次查看或复制编排配置；首次上线心跳后即自动清除。
func savePendingBootstrapToken(ctx context.Context, nodeUID, agentToken string, updatedBy int64) error {
	cipher, err := crypto.EncryptSecret(agentToken)
	if err != nil {
		return gerror.Wrap(err, "加密暂存节点接入令牌失败")
	}
	key := pendingBootstrapKey(nodeUID)
	var existing *entity.SystemSettings
	if err = dao.SystemSettings.Ctx(ctx).Where(do.SystemSettings{SettingKey: key}).Scan(&existing); err != nil {
		return gerror.Wrap(err, "查询节点暂存令牌记录失败")
	}
	if existing == nil {
		_, err = dao.SystemSettings.Ctx(ctx).Data(do.SystemSettings{
			SettingKey:  key,
			ValueCipher: cipher,
			UpdatedBy:   updatedBy,
		}).Insert()
	} else {
		_, err = dao.SystemSettings.Ctx(ctx).
			Where(do.SystemSettings{Id: existing.Id}).
			Data(do.SystemSettings{
				ValueCipher: cipher,
				UpdatedBy:   updatedBy,
			}).Update()
	}
	if err != nil {
		return gerror.Wrap(err, "保存节点暂存令牌失败")
	}
	defaultHeartbeatCoord.MarkBootstrapPending(nodeUID)
	return nil
}

// loadPendingBootstrapToken 读取并解密尚未接入节点的暂存令牌，并校验其与当前节点令牌哈希一致。
func loadPendingBootstrapToken(ctx context.Context, nodeUID, expectedHash string) (string, bool) {
	var rec *entity.SystemSettings
	if err := dao.SystemSettings.Ctx(ctx).Where(do.SystemSettings{SettingKey: pendingBootstrapKey(nodeUID)}).Scan(&rec); err != nil || rec == nil || rec.ValueCipher == "" {
		return "", false
	}
	plain, err := crypto.DecryptSecret(rec.ValueCipher)
	if err != nil || strings.TrimSpace(plain) == "" {
		return "", false
	}
	if expectedHash != "" && crypto.SHA256Hex(plain) != expectedHash {
		return "", false
	}
	return plain, true
}

// clearPendingBootstrapToken 在节点首次成功上报心跳或被移除时清理暂存令牌密文，守住已上线凭据不回显红线。
func clearPendingBootstrapToken(ctx context.Context, nodeUID string) error {
	if strings.TrimSpace(nodeUID) == "" {
		return nil
	}
	_, err := dao.SystemSettings.Ctx(ctx).
		Where(do.SystemSettings{SettingKey: pendingBootstrapKey(nodeUID)}).
		Delete()
	return err
}

// isNodePendingConnection 判断节点是否尚未成功接入过（无历史心跳且当前未在线）。
func (s *Service) isNodePendingConnection(n *entity.Nodes) bool {
	if n == nil {
		return false
	}
	if s.hub.IsOnline(n.NodeUid) || n.Status == consts.NodeStatusOnline {
		return false
	}
	return n.LastHeartbeatAt == nil || n.LastHeartbeatAt.IsZero()
}

// UpdateNode 修改计算节点配置（名称、所属节点池、预设架构、直连入口地址）。
func (s *Service) UpdateNode(ctx context.Context, req *v1.UpdateNodeReq) (*v1.UpdateNodeRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !authUser.IsSuperAdmin() || !authUser.HasScope(consts.ScopeAdminWrite) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可修改节点配置")
	}

	var target *entity.Nodes
	if err = dao.Nodes.Ctx(ctx).Where(do.Nodes{Id: req.Id}).Scan(&target); err != nil {
		return nil, gerror.Wrap(err, "查询节点失败")
	}
	if target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "节点不存在")
	}

	var curPool *entity.NodePools
	if err = dao.NodePools.Ctx(ctx).Where(do.NodePools{Id: target.PoolId}).Scan(&curPool); err != nil {
		return nil, gerror.Wrap(err, "查询当前节点池失败")
	}
	targetPool := curPool

	if reqPoolSlug := strings.TrimSpace(req.PoolSlug); reqPoolSlug != "" && (curPool == nil || curPool.Slug != reqPoolSlug) {
		var nextPool *entity.NodePools
		if err = dao.NodePools.Ctx(ctx).Where(do.NodePools{Slug: reqPoolSlug}).Scan(&nextPool); err != nil {
			return nil, gerror.Wrap(err, "查询目标节点池失败")
		}
		if nextPool == nil {
			return nil, gerror.NewCode(gcode.CodeNotFound, "目标节点池不存在")
		}
		// 驱动类型变更仅允许在节点离线且未绑定任何应用时进行，避免已部署应用调度错乱
		if nextPool.DriverType != target.DriverType {
			if s.hub.IsOnline(target.NodeUid) || target.Status == consts.NodeStatusOnline {
				return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "节点当前在线，不能切换至不同驱动类型的节点池；请先停止 Agent 后再调整")
			}
			boundApps, countErr := dao.Apps.Ctx(ctx).Where(do.Apps{AssignedNodeId: target.Id}).Count()
			if countErr != nil {
				return nil, gerror.Wrap(countErr, "校验节点绑定应用失败")
			}
			if boundApps > 0 {
				return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "该节点已绑定 %d 个应用，不能切换至不同驱动类型的节点池", boundApps)
			}
		}
		targetPool = nextPool
	}
	if targetPool == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "归属节点池不存在")
	}

	newName := strings.TrimSpace(req.NodeName)
	newRegion := strings.TrimSpace(req.Region)
	newArch := strings.TrimSpace(req.Arch)
	newDirectURL := strings.TrimSpace(req.DirectIngressUrl)
	regionChanged := !strings.EqualFold(strings.TrimSpace(target.Region), newRegion)

	updateData := do.Nodes{
		Name:             newName,
		Region:           newRegion,
		PoolId:           targetPool.Id,
		DriverType:       targetPool.DriverType,
		DirectIngressUrl: newDirectURL,
	}
	// 仅在显式提供架构或允许清空（未连接节点）时覆盖，避免误清空已上线节点的心跳架构
	if newArch != "" || s.isNodePendingConnection(target) {
		updateData.Arch = newArch
	} else {
		newArch = target.Arch
	}

	if _, err = dao.Nodes.Ctx(ctx).Where(do.Nodes{Id: target.Id}).Data(updateData).Update(); err != nil {
		return nil, gerror.Wrap(err, "更新节点配置失败")
	}

	audit.Record(ctx, "node.update", "node", target.NodeUid, map[string]any{
		"node_id":            target.Id,
		"node_name":          newName,
		"region":             newRegion,
		"pool_slug":          targetPool.Slug,
		"driver_type":        targetPool.DriverType,
		"arch":               newArch,
		"direct_ingress_url": newDirectURL,
	})
	if regionChanged {
		// 节点地域分组变更时，立即重新调度该节点的同区边缘网关分配并广播最新路由快照
		go tunnel.DefaultGatewayHub().ReconcileAllAgents(context.Background())
		tunnel.DefaultGatewayHub().ScheduleSnapshotBroadcast()
	}

	tunnelAlive := s.hub.IsOnline(target.NodeUid)
	status := resolveNodeEffectiveStatus(target.Status, tunnelAlive)
	lastHB := ""
	if target.LastHeartbeatAt != nil && !target.LastHeartbeatAt.IsZero() {
		lastHB = target.LastHeartbeatAt.Time.Format(time.RFC3339)
	}

	return &v1.UpdateNodeRes{
		Node: v1.NodeItem{
			Id:               target.Id,
			NodeUid:          target.NodeUid,
			PoolId:           targetPool.Id,
			PoolSlug:         targetPool.Slug,
			Name:             newName,
			Region:           newRegion,
			DriverType:       targetPool.DriverType,
			DirectIngressUrl: newDirectURL,
			Status:           status,
			Draining:         target.Status == consts.NodeStatusDraining,
			TunnelAlive:      tunnelAlive,
			Arch:             newArch,
			LastHeartbeatAt:  lastHB,
		},
	}, nil
}

// GetPendingBootstrapToken 再次查看（或主动重置）尚未连接成功节点的接入令牌与编排参数。
// 一旦节点首次连接并上报过心跳，即禁止再次查看明文令牌。
func (s *Service) GetPendingBootstrapToken(ctx context.Context, req *v1.GetBootstrapTokenReq) (*v1.GetBootstrapTokenRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !authUser.IsSuperAdmin() || !authUser.HasScope(consts.ScopeAdminWrite) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可查看节点接入令牌")
	}

	var target *entity.Nodes
	if err = dao.Nodes.Ctx(ctx).Where(do.Nodes{Id: req.Id}).Scan(&target); err != nil {
		return nil, gerror.Wrap(err, "查询节点失败")
	}
	if target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "节点不存在")
	}
	if !s.isNodePendingConnection(target) {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "该节点已成功连接过，出于安全策略不再支持回显明文令牌")
	}

	// 若未要求重置且存在与当前哈希一致的暂存密文，直接原样返回，避免打断正在部署启动中的 Agent
	if !req.Regenerate {
		if plain, ok := loadPendingBootstrapToken(ctx, target.NodeUid, target.AgentTokenHash); ok {
			return &v1.GetBootstrapTokenRes{
				NodeUid:     target.NodeUid,
				AgentToken:  plain,
				DriverType:  target.DriverType,
				ConnectPath: "/agent/connect",
				Regenerated: false,
			}, nil
		}
	}

	// 兼容升级前创建的未接入节点或主动重置场景：重新签发令牌、更新哈希并加密暂存
	newToken, err := crypto.GenerateRandomToken("fna_", 32)
	if err != nil {
		return nil, err
	}
	if _, err = dao.Nodes.Ctx(ctx).
		Where(do.Nodes{Id: target.Id}).
		Data(do.Nodes{AgentTokenHash: crypto.SHA256Hex(newToken)}).
		Update(); err != nil {
		return nil, gerror.Wrap(err, "重置节点认证令牌失败")
	}
	if err = savePendingBootstrapToken(ctx, target.NodeUid, newToken, authUser.UserId); err != nil {
		return nil, err
	}

	audit.Record(ctx, "node.bootstrap_token_regenerate", "node", target.NodeUid, map[string]any{
		"node_id":    target.Id,
		"node_name":  target.Name,
		"explicit":   req.Regenerate,
	})

	return &v1.GetBootstrapTokenRes{
		NodeUid:     target.NodeUid,
		AgentToken:  newToken,
		DriverType:  target.DriverType,
		ConnectPath: "/agent/connect",
		Regenerated: true,
	}, nil
}
