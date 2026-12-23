package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	svcBilling "github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) SubscribeAppPlan(ctx context.Context, req *v1.SubscribeAppPlanReq) (res *v1.SubscribeAppPlanRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	result, err := c.svc.SubscribeAppPlan(ctx, u.UserId, u.IsSuperAdmin(), svcBilling.SubscribeAppPlanInput{
		AppID:       req.AppId,
		PlanID:      req.PlanId,
		OveragePayg: req.OveragePayg,
		AutoRenew:   req.AutoRenew,
	})
	if err != nil {
		return nil, err
	}
	return &v1.SubscribeAppPlanRes{
		Subscription: *result.Subscription,
		ChargedMicro: result.ChargedMicro,
		RefundMicro:  result.RefundMicro,
	}, nil
}
