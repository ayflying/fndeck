package app

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) Migrate(ctx context.Context, req *v1.MigrateReq) (res *v1.MigrateRes, err error) {
	return c.appSvc.StartMigration(ctx, req)
}
