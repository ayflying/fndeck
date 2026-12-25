package gateway

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/gateway/v1"
	"github.com/ayflying/fndeck/server/internal/service/gatewaymgr"
)

func (c *ControllerV1) Update(ctx context.Context, req *v1.UpdateReq) (res *v1.UpdateRes, err error) {
	view, err := c.svc.Update(ctx, gatewaymgr.UpdateInput{
		Id:         req.Id,
		Name:       req.Name,
		Region:     req.Region,
		PublicUrl:  req.PublicUrl,
		AgentWsUrl: req.AgentWsUrl,
		PeerUrl:    req.PeerUrl,
		Weight:     req.Weight,
		MaxAgents:  req.MaxAgents,
		Draining:   req.Draining,
	})
	if err != nil {
		return nil, err
	}
	return &v1.UpdateRes{Gateway: toEdgeGatewayItem(*view)}, nil
}
