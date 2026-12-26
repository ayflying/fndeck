package app

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) DeletePort(ctx context.Context, req *v1.DeletePortReq) (res *v1.DeletePortRes, err error) {
	return c.appSvc.DeletePort(ctx, req)
}
