package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
)

func (c *ControllerV1) AdminListPlans(ctx context.Context, req *v1.AdminListPlansReq) (res *v1.AdminListPlansRes, err error) {
	if _, err = requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	items, err := c.svc.ListPlans(ctx, false)
	if err != nil {
		return nil, err
	}
	return &v1.AdminListPlansRes{Items: items}, nil
}
