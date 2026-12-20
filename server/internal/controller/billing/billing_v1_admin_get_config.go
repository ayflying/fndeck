package billing

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/billing/v1"
)

func (c *ControllerV1) AdminGetConfig(ctx context.Context, req *v1.AdminGetConfigReq) (res *v1.AdminGetConfigRes, err error) {
	if _, err = requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	return &v1.AdminGetConfigRes{
		Config: c.cfgSvc.GetBillingConfig(ctx),
	}, nil
}
