package node

import (
	"context"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/autoupdate"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
)

func (c *ControllerV1) GetAutoUpdateConfig(ctx context.Context, _ *v1.GetAutoUpdateConfigReq) (res *v1.GetAutoUpdateConfigRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !u.IsSuperAdmin() {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可查看自动更新配置")
	}
	cfg := sysconfig.New().GetAutoUpdateConfig(ctx)
	agentRunning, gwRunning := autoupdate.SnapshotRolloutRunning()
	consensus := autoupdate.SnapshotHubCluster(ctx)
	return &v1.GetAutoUpdateConfigRes{
		HubVersion:        consts.CurrentVersion(),
		HubBuildCommit:    consts.CurrentBuildCommit(),
		HubClusterMode:    consensus.ClusterMode,
		HubClusterReady:   consensus.Ready,
		HubOnlineCount:    consensus.OnlineCount,
		HubExpectedCount:  consensus.Expected,
		HubClusterMessage: consensus.Message,
		Config: v1.AutoUpdateConfigView{
			AutoUpdateAgent:            cfg.AutoUpdateAgent,
			AutoUpdateGateway:          cfg.AutoUpdateGateway,
			CheckIntervalMin:           cfg.CheckIntervalMin,
			CanaryWaitSec:              cfg.CanaryWaitSec,
			LongConnDrainTimeoutSec:    cfg.LongConnDrainTimeoutSec,
			GatewayPreDrainSec:         cfg.GatewayPreDrainSec,
			MaintenanceWindow:          cfg.MaintenanceWindow,
			DeferSingleReplicaWhenBusy: cfg.DeferSingleReplicaWhenBusy,
			AgentImageOverride:         cfg.AgentImageOverride,
			GatewayImageOverride:       cfg.GatewayImageOverride,
		},
		AgentRolloutRunning:   agentRunning,
		GatewayRolloutRunning: gwRunning,
	}, nil
}
