package node

import (
	"context"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/autoupdate"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	svcNode "github.com/ayflying/fndeck/server/internal/service/node"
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
	hubInstances := make([]v1.HubInstanceItem, 0, len(consensus.Instances))
	for _, inst := range consensus.Instances {
		hubInstances = append(hubInstances, svcNode.ToHubInstanceItem(inst))
	}
	latestVer := consensus.LatestVersion
	if latestVer == "" {
		latestVer = consts.CurrentVersion()
	}
	latestCommit := consensus.LatestCommit
	if latestCommit == "" {
		latestCommit = consts.CurrentBuildCommit()
	}
	return &v1.GetAutoUpdateConfigRes{
		HubVersion:        consts.CurrentVersion(),
		HubBuildCommit:    consts.CurrentBuildCommit(),
		HubLatestVersion:  latestVer,
		HubLatestCommit:   latestCommit,
		HubClusterMode:    consensus.ClusterMode,
		HubClusterReady:   consensus.Ready,
		HubOnlineCount:    consensus.OnlineCount,
		HubExpectedCount:  consensus.Expected,
		HubClusterMessage: consensus.Message,
		HubInstances:      hubInstances,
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
