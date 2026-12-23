package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) UpdateSubscription(ctx context.Context, req *v1.UpdateSubscriptionReq) (res *v1.UpdateSubscriptionRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	sub, err := c.svc.UpdateSubscriptionSettings(ctx, u.UserId, req.OveragePayg, req.AutoRenew)
	if err != nil {
		return nil, err
	}
	return &v1.UpdateSubscriptionRes{Subscription: *sub}, nil
}
