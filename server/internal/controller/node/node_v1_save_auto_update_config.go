package node

import (
	"context"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/autoupdate"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
)

func (c *ControllerV1) SaveAutoUpdateConfig(ctx context.Context, req *v1.SaveAutoUpdateConfigReq) (res *v1.SaveAutoUpdateConfigRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !u.IsSuperAdmin() || !u.HasScope(consts.ScopeAdminWrite) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可修改自动更新配置")
	}
	if err = autoupdate.ValidateMaintenanceWindow(req.MaintenanceWindow); err != nil {
		return nil, err
	}
	cur := sysconfig.New().GetAutoUpdateConfig(ctx)
	deferSingle := cur.DeferSingleReplicaWhenBusy
	if req.DeferSingleReplicaWhenBusy != nil {
		deferSingle = *req.DeferSingleReplicaWhenBusy
	}
	saved, err := sysconfig.New().SaveAutoUpdateConfig(ctx, u.UserId, autoupdate.Config{
		AutoUpdateAgent:            req.AutoUpdateAgent,
		AutoUpdateGateway:          req.AutoUpdateGateway,
		CheckIntervalMin:           req.CheckIntervalMin,
		CanaryWaitSec:              req.CanaryWaitSec,
		LongConnDrainTimeoutSec:    req.LongConnDrainTimeoutSec,
		GatewayPreDrainSec:         req.GatewayPreDrainSec,
		MaintenanceWindow:          req.MaintenanceWindow,
		DeferSingleReplicaWhenBusy: deferSingle,
		AgentImageOverride:         req.AgentImageOverride,
		GatewayImageOverride:       req.GatewayImageOverride,
	})
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, "sysconfig.auto_update", "system", "auto_update", map[string]any{
		"auto_update_agent":              saved.AutoUpdateAgent,
		"auto_update_gateway":            saved.AutoUpdateGateway,
		"check_interval_min":             saved.CheckIntervalMin,
		"long_conn_drain_timeout_sec":    saved.LongConnDrainTimeoutSec,
		"gateway_pre_drain_sec":          saved.GatewayPreDrainSec,
		"maintenance_window":             saved.MaintenanceWindow,
		"defer_single_replica_when_busy": saved.DeferSingleReplicaWhenBusy,
	})
	return &v1.SaveAutoUpdateConfigRes{
		Config: v1.AutoUpdateConfigView{
			AutoUpdateAgent:            saved.AutoUpdateAgent,
			AutoUpdateGateway:          saved.AutoUpdateGateway,
			CheckIntervalMin:           saved.CheckIntervalMin,
			CanaryWaitSec:              saved.CanaryWaitSec,
			LongConnDrainTimeoutSec:    saved.LongConnDrainTimeoutSec,
			GatewayPreDrainSec:         saved.GatewayPreDrainSec,
			MaintenanceWindow:          saved.MaintenanceWindow,
			DeferSingleReplicaWhenBusy: saved.DeferSingleReplicaWhenBusy,
			AgentImageOverride:         saved.AgentImageOverride,
			GatewayImageOverride:       saved.GatewayImageOverride,
		},
	}, nil
}
