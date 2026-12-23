package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	svcBilling "github.com/ayflying/fndeck/server/internal/service/billing"
)

func (c *ControllerV1) AdminAssignAppSubscription(ctx context.Context, req *v1.AdminAssignAppSubscriptionReq) (res *v1.AdminAssignAppSubscriptionRes, err error) {
	u, err := requireSuperAdmin(ctx)
	if err != nil {
		return nil, err
	}
	sub, err := c.svc.AdminAssignAppSubscription(ctx, u.UserId, req.AppId, svcBilling.AdminAssignAppSubscriptionInput{
		PlanID:       req.PlanId,
		DurationDays: req.DurationDays,
		OveragePayg:  req.OveragePayg,
		Remark:       req.Remark,
	})
	if err != nil {
		return nil, err
	}
	return &v1.AdminAssignAppSubscriptionRes{Subscription: sub}, nil
}
