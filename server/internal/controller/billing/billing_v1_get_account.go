package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) GetAccount(ctx context.Context, req *v1.GetAccountReq) (res *v1.GetAccountRes, err error) {
	u, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	acct, err := c.svc.GetAccountSummary(ctx, u.UserId)
	if err != nil {
		return nil, err
	}
	return &v1.GetAccountRes{
		Account: *acct,
		Pricing: c.cfgSvc.GetBillingConfig(ctx),
	}, nil
}
