package app

import (
	"context"

	"github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) UsageOverview(ctx context.Context, req *v1.UsageOverviewReq) (res *v1.UsageOverviewRes, err error) {
	return c.appSvc.UsageOverview(ctx, req)
}
