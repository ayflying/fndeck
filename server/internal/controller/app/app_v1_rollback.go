package app

import (
	"context"

	"github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) Rollback(ctx context.Context, req *v1.RollbackReq) (res *v1.RollbackRes, err error) {
	return c.appSvc.Rollback(ctx, req)
}
