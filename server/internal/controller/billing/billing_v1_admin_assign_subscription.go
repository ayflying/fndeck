package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	svcBilling "github.com/ayflying/fndeck/server/internal/service/billing"
)

func (c *ControllerV1) AdminAssignSubscription(ctx context.Context, req *v1.AdminAssignSubscriptionReq) (res *v1.AdminAssignSubscriptionRes, err error) {
	u, err := requireSuperAdmin(ctx)
	if err != nil {
		return nil, err
	}
	sub, err := c.svc.AdminAssignSubscription(ctx, u.UserId, req.UserId, svcBilling.AdminAssignSubscriptionInput{
		PlanID:       req.PlanId,
		DurationDays: req.DurationDays,
		OveragePayg:  req.OveragePayg,
		Remark:       req.Remark,
	})
	if err != nil {
		return nil, err
	}
	return &v1.AdminAssignSubscriptionRes{Subscription: sub}, nil
}
