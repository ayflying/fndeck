package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) TestOTLP(ctx context.Context, req *v1.TestOTLPReq) (res *v1.TestOTLPRes, err error) {
	return c.svc.TestOTLP(ctx, req)
}
