package gateway

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/gateway/v1"
)

func (c *ControllerV1) SetDraining(ctx context.Context, req *v1.SetDrainingReq) (res *v1.SetDrainingRes, err error) {
	view, err := c.svc.SetDraining(ctx, req.Id, req.Draining)
	if err != nil {
		return nil, err
	}
	return &v1.SetDrainingRes{Gateway: toEdgeGatewayItem(*view)}, nil
}
