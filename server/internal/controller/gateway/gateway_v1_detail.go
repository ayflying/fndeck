package gateway

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/gateway/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
)

func (c *ControllerV1) Detail(ctx context.Context, req *v1.DetailReq) (res *v1.DetailRes, err error) {
	detail, err := c.svc.Detail(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	agents := make([]v1.GatewayConnectedAgentItem, 0, len(detail.ConnectedAgents))
	for _, a := range detail.ConnectedAgents {
		agents = append(agents, v1.GatewayConnectedAgentItem{
			NodeId:   a.NodeId,
			NodeUid:  a.NodeUid,
			Name:     a.Name,
			PoolSlug: a.PoolSlug,
			Region:   a.Region,
			Status:   a.Status,
			Arch:     a.Arch,
		})
	}
	return &v1.DetailRes{
		HubVersion:          consts.CurrentVersion(),
		HubBuildCommit:      consts.CurrentBuildCommit(),
		Gateway:             toEdgeGatewayItem(detail.Gateway),
		TunnelAlive:         detail.TunnelAlive,
		EffectiveAgentWsUrl: detail.EffectiveAgentWsUrl,
		AgentWsSource:       detail.AgentWsSource,
		EffectivePeerUrl:    detail.EffectivePeerUrl,
		ReportedPublicUrl:   detail.ReportedPublicUrl,
		HostIps:             detail.HostIps,
		PendingLogs:         detail.PendingLogs,
		DroppedLogs:         detail.DroppedLogs,
		ActiveLongConns:     detail.ActiveLongConns,
		ConnectedAgents:     agents,
	}, nil
}
