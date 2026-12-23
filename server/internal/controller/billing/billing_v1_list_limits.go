package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) ListLimits(ctx context.Context, req *v1.ListLimitsReq) (res *v1.ListLimitsRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	items, err := c.svc.ListLimits(ctx, u.UserId)
	if err != nil {
		return nil, err
	}
	return &v1.ListLimitsRes{
		Items:       items,
		HighestPlan: c.svc.GetHighestPlanCeiling(ctx),
	}, nil
}
