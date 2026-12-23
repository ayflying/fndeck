package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) ListSecurityBans(ctx context.Context, req *v1.ListSecurityBansReq) (res *v1.ListSecurityBansRes, err error) {
	return c.svc.ListSecurityBans(ctx, req)
}
