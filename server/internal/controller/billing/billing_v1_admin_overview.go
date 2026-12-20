package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
)

func (c *ControllerV1) AdminOverview(ctx context.Context, req *v1.AdminOverviewReq) (res *v1.AdminOverviewRes, err error) {
	if _, err = requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	overview, err := c.svc.AdminOverview(ctx, req.Days)
	if err != nil {
		return nil, err
	}
	return &v1.AdminOverviewRes{Overview: *overview}, nil
}
