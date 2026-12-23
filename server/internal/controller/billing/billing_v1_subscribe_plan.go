package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	svcBilling "github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) SubscribePlan(ctx context.Context, req *v1.SubscribePlanReq) (res *v1.SubscribePlanRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	sub, err := c.svc.SubscribePlan(ctx, u.UserId, svcBilling.SubscribePlanInput{
		PlanID:      req.PlanId,
		OveragePayg: req.OveragePayg,
		AutoRenew:   req.AutoRenew,
	})
	if err != nil {
		return nil, err
	}
	return &v1.SubscribePlanRes{Subscription: *sub}, nil
}
