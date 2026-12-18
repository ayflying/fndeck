package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) UpdateUser(ctx context.Context, req *v1.UpdateUserReq) (res *v1.UpdateUserRes, err error) {
	return c.svc.UpdateUser(ctx, req)
}
