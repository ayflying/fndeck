package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) SaveSecurity(ctx context.Context, req *v1.SaveSecurityReq) (res *v1.SaveSecurityRes, err error) {
	return c.svc.SaveSecurity(ctx, req)
}
