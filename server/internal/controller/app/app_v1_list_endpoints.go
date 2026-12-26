package app

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) ListEndpoints(ctx context.Context, req *v1.ListEndpointsReq) (res *v1.ListEndpointsRes, err error) {
	return c.appSvc.ListEndpoints(ctx, req)
}
