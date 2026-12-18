package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) DeleteGroup(ctx context.Context, req *v1.DeleteGroupReq) (res *v1.DeleteGroupRes, err error) {
	return c.svc.DeleteGroup(ctx, req)
}
