package app

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) ListCrons(ctx context.Context, req *v1.ListCronsReq) (res *v1.ListCronsRes, err error) {
	return c.appSvc.ListCrons(ctx, req)
}
