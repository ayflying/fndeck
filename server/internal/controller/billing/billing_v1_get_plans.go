package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) GetPlans(ctx context.Context, req *v1.GetPlansReq) (res *v1.GetPlansRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	plans, err := c.svc.ListPlans(ctx, true)
	if err != nil {
		return nil, err
	}
	sub, err := c.svc.GetUserSubscription(ctx, u.UserId)
	if err != nil {
		return nil, err
	}
	return &v1.GetPlansRes{
		Plans:        plans,
		Subscription: sub,
	}, nil
}
