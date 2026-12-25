package gateway

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/gateway/v1"
	"github.com/ayflying/fndeck/server/internal/service/gatewaymgr"
)

func (c *ControllerV1) Create(ctx context.Context, req *v1.CreateReq) (res *v1.CreateRes, err error) {
	view, token, err := c.svc.Create(ctx, gatewaymgr.CreateInput{
		Name:       req.Name,
		Region:     req.Region,
		PublicUrl:  req.PublicUrl,
		AgentWsUrl: req.AgentWsUrl,
		PeerUrl:    req.PeerUrl,
		Weight:     req.Weight,
		MaxAgents:  req.MaxAgents,
	})
	if err != nil {
		return nil, err
	}
	return &v1.CreateRes{
		Gateway:      toEdgeGatewayItem(*view),
		GatewayToken: token,
		ConnectPath:  "/gateway/connect",
	}, nil
}
