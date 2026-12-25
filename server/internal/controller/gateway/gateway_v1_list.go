package gateway

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/gateway/v1"
)

func (c *ControllerV1) List(ctx context.Context, _ *v1.ListReq) (res *v1.ListRes, err error) {
	items, err := c.svc.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]v1.EdgeGatewayItem, 0, len(items))
	for _, it := range items {
		out = append(out, toEdgeGatewayItem(it))
	}
	return &v1.ListRes{Gateways: out}, nil
}
