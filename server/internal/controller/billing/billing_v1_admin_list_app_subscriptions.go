package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
)

func (c *ControllerV1) AdminListAppSubscriptions(ctx context.Context, req *v1.AdminListAppSubscriptionsReq) (res *v1.AdminListAppSubscriptionsRes, err error) {
	if _, err = requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	items, err := c.svc.AdminListAppSubscriptions(ctx, req.Keyword)
	if err != nil {
		return nil, err
	}
	return &v1.AdminListAppSubscriptionsRes{Items: items}, nil
}
