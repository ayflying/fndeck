package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) Dashboard(ctx context.Context, req *v1.DashboardReq) (res *v1.DashboardRes, err error) {
	return c.svc.Dashboard(ctx, req)
}
