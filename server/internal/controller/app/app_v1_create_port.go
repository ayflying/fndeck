package app

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) CreatePort(ctx context.Context, req *v1.CreatePortReq) (res *v1.CreatePortRes, err error) {
	return c.appSvc.CreatePort(ctx, req)
}
