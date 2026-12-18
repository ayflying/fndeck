package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) ListUsers(ctx context.Context, req *v1.ListUsersReq) (res *v1.ListUsersRes, err error) {
	return c.svc.ListUsers(ctx, req)
}
