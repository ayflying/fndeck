package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
)

func (c *ControllerV1) AdminListAccounts(ctx context.Context, req *v1.AdminListAccountsReq) (res *v1.AdminListAccountsRes, err error) {
	if _, err = requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	items, err := c.svc.AdminListAccounts(ctx, req.Keyword)
	if err != nil {
		return nil, err
	}
	return &v1.AdminListAccountsRes{Items: items}, nil
}
