package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) SaveOTLP(ctx context.Context, req *v1.SaveOTLPReq) (res *v1.SaveOTLPRes, err error) {
	return c.svc.SaveOTLP(ctx, req)
}
