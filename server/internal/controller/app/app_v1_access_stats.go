package app

import (
	"context"

	"github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) AccessStats(ctx context.Context, req *v1.AccessStatsReq) (res *v1.AccessStatsRes, err error) {
	return c.appSvc.AccessStats(ctx, req)
}
