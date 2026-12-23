package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) UpdateAppSubscription(ctx context.Context, req *v1.UpdateAppSubscriptionReq) (res *v1.UpdateAppSubscriptionRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	sub, err := c.svc.UpdateAppSubscriptionSettings(ctx, u.UserId, u.IsSuperAdmin(), req.AppId, req.OveragePayg, req.AutoRenew)
	if err != nil {
		return nil, err
	}
	return &v1.UpdateAppSubscriptionRes{Subscription: *sub}, nil
}
