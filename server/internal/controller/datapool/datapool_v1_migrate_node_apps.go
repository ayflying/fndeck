package datapool

import (
	"context"

	"github.com/ayflying/fndeck/server/api/datapool/v1"
)

func (c *ControllerV1) MigrateNodeApps(ctx context.Context, req *v1.MigrateNodeAppsReq) (res *v1.MigrateNodeAppsRes, err error) {
	return c.appSvc.StartDataNodeAppsMigration(ctx, req)
}
