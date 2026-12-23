package app

import (
	"context"

	"github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) DetailById(ctx context.Context, req *v1.DetailByIdReq) (res *v1.DetailByIdRes, err error) {
	return c.appSvc.DetailById(ctx, req)
}
