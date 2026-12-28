package datapool

import (
	"context"

	"github.com/ayflying/fndeck/server/api/datapool/v1"
)

func (c *ControllerV1) ListNodeMigrations(ctx context.Context, req *v1.ListNodeMigrationsReq) (res *v1.ListNodeMigrationsRes, err error) {
	return c.appSvc.ListDataNodeMigrations(ctx, req)
}
