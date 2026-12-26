package gatewaymgr

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// VerifyGatewayCredentials 校验接入 Hub 的边缘网关 UID 与令牌哈希，并将状态标记为在线/排空中。
func (s *Service) VerifyGatewayCredentials(rawCtx any, gatewayUID, token string) (*tunnel.AssignedGateway, bool, error) {
	ctx, ok := rawCtx.(context.Context)
	if !ok || ctx == nil {
		ctx = context.Background()
	}
	var rec *entity.EdgeGateways
	if err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{GatewayUid: strings.TrimSpace(gatewayUID)}).Scan(&rec); err != nil || rec == nil {
		return nil, false, gerror.NewCode(gcode.CodeNotAuthorized, "未知边缘网关标识")
	}
	if rec.Status == consts.GatewayStatusDisabled {
		return nil, false, gerror.NewCode(gcode.CodeNotAuthorized, "该边缘网关已被禁用")
	}
	if crypto.SHA256Hex(strings.TrimSpace(token)) != strings.TrimSpace(rec.TokenHash) {
		return nil, false, gerror.NewCode(gcode.CodeNotAuthorized, "边缘网关认证令牌无效")
	}
	nextStatus := consts.GatewayStatusOnline
	if rec.Draining {
		nextStatus = consts.GatewayStatusDraining
	}
	_, _ = dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: rec.Id}).Data(do.EdgeGateways{
		Status:          nextStatus,
		LastHeartbeatAt: gtime.Now(),
	}).Update()

	meta := toAssignedGateway(rec)
	return &meta, rec.Draining, nil
}

// OnGatewayHeartbeat 持久化边缘网关实时心跳统计（连接数、封禁数、日志队列水位与宿主机指标）。
func (s *Service) OnGatewayHeartbeat(gatewayUID string, hb tunnel.GatewayHeartbeatPayload) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var rec *entity.EdgeGateways
	if err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{GatewayUid: gatewayUID}).Scan(&rec); err != nil || rec == nil {
		return
	}
	metrics := hb.Metrics
	if metrics == nil {
		metrics = map[string]any{}
	}
	metrics["pending_logs"] = hb.PendingLogs
	metrics["dropped_logs"] = hb.DroppedLogs
	metrics["node_uids"] = hb.NodeUIDs
	rawMetrics, _ := json.Marshal(metrics)

	nextStatus := consts.GatewayStatusOnline
	if rec.Draining || hb.Draining {
		nextStatus = consts.GatewayStatusDraining
	}
	_, _ = dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: rec.Id}).Data(do.EdgeGateways{
		Status:          nextStatus,
		ConnectedAgents: hb.ConnectedAgents,
		ActiveConns:     hb.ActiveConns,
		BlockedIpsCount: hb.BlockedIPsCount,
		Version:         strings.TrimSpace(hb.Version),
		Arch:            strings.TrimSpace(hb.Arch),
		MetricsJson:     string(rawMetrics),
		LastHeartbeatAt: gtime.Now(),
	}).Update()
}

// OnGatewayDisconnect 边缘网关断开时回写数据库状态为 offline 并归零实时连接统计。
func (s *Service) OnGatewayDisconnect(gatewayUID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{GatewayUid: gatewayUID}).Data(do.EdgeGateways{
		Status:          consts.GatewayStatusOffline,
		ConnectedAgents: 0,
		ActiveConns:     0,
	}).Update()
}

// OnEdgeUsageReport 将边缘网关低频预聚合上报的计费增量精确写入中心计费计量引擎。
func (s *Service) OnEdgeUsageReport(_ string, payload tunnel.GatewayReportUsagePayload) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	meter := billing.DefaultMeter()
	for _, u := range payload.Usage {
		if u.AppID <= 0 || u.OwnerUserID <= 0 {
			continue
		}
		meta := &billing.AppOwnerMeta{
			AppID:       u.AppID,
			WorkspaceID: u.WorkspaceID,
			OwnerUserID: u.OwnerUserID,
			PoolID:      u.PoolID,
		}
		if u.FnInvocations > 0 || u.FnEgressBytes > 0 || u.FnGBs > 0 || u.FnVCPUSec > 0 {
			meter.RecordFunctionComputeUsage(ctx, meta, u.FnInvocations, u.FnVCPUSec, 0, u.FnGBs, 0, u.FnEgressBytes)
		}
		if u.StaticRequests > 0 || u.StaticEgress > 0 {
			meter.RecordStaticUsage(ctx, meta, u.StaticRequests, u.StaticEgress)
		}
	}
}
