package app

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) ListMigrations(ctx context.Context, req *v1.ListMigrationsReq) (res *v1.ListMigrationsRes, err error) {
	return c.appSvc.ListMigrations(ctx, req)
}
