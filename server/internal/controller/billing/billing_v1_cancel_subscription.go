package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) CancelSubscription(ctx context.Context, req *v1.CancelSubscriptionReq) (res *v1.CancelSubscriptionRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	refundMicro, err := c.svc.CancelSubscription(ctx, u.UserId)
	if err != nil {
		return nil, err
	}
	return &v1.CancelSubscriptionRes{RefundMicro: refundMicro}, nil
}
