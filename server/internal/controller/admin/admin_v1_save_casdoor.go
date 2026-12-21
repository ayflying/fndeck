package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) SaveCasdoor(ctx context.Context, req *v1.SaveCasdoorReq) (res *v1.SaveCasdoorRes, err error) {
	return c.svc.SaveCasdoor(ctx, req)
}
