package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) SaveGeneral(ctx context.Context, req *v1.SaveGeneralReq) (res *v1.SaveGeneralRes, err error) {
	return c.svc.SaveGeneral(ctx, req)
}
