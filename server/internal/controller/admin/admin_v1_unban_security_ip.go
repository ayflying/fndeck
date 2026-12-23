package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) UnbanSecurityIP(ctx context.Context, req *v1.UnbanSecurityIPReq) (res *v1.UnbanSecurityIPRes, err error) {
	return c.svc.UnbanSecurityIP(ctx, req)
}
