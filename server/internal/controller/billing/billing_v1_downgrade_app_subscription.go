package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) DowngradeAppSubscription(ctx context.Context, req *v1.DowngradeAppSubscriptionReq) (res *v1.DowngradeAppSubscriptionRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	refundMicro, sub, err := c.svc.DowngradeAppSubscriptionToFree(ctx, u.UserId, u.IsSuperAdmin(), req.AppId)
	if err != nil {
		return nil, err
	}
	return &v1.DowngradeAppSubscriptionRes{
		RefundMicro:  refundMicro,
		Subscription: sub,
	}, nil
}
