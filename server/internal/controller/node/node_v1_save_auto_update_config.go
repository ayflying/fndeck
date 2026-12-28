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
	saved, err := sysconfig.New().SaveAutoUpdateConfig(ctx, u.UserId, autoupdate.Config{
		AutoUpdateAgent:      req.AutoUpdateAgent,
		AutoUpdateGateway:    req.AutoUpdateGateway,
		CheckIntervalMin:     req.CheckIntervalMin,
		CanaryWaitSec:        req.CanaryWaitSec,
		AgentImageOverride:   req.AgentImageOverride,
		GatewayImageOverride: req.GatewayImageOverride,
	})
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, "sysconfig.auto_update", "system", "auto_update", map[string]any{
		"auto_update_agent":   saved.AutoUpdateAgent,
		"auto_update_gateway": saved.AutoUpdateGateway,
		"check_interval_min":  saved.CheckIntervalMin,
	})
	return &v1.SaveAutoUpdateConfigRes{
		Config: v1.AutoUpdateConfigView{
			AutoUpdateAgent:      saved.AutoUpdateAgent,
			AutoUpdateGateway:    saved.AutoUpdateGateway,
			CheckIntervalMin:     saved.CheckIntervalMin,
			CanaryWaitSec:        saved.CanaryWaitSec,
			AgentImageOverride:   saved.AgentImageOverride,
			GatewayImageOverride: saved.GatewayImageOverride,
		},
	}, nil
}
