package workspace

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/workspace/v1"
)

func (c *ControllerV1) SearchUsers(ctx context.Context, req *v1.SearchUsersReq) (res *v1.SearchUsersRes, err error) {
	return c.wsSvc.SearchUsers(ctx, req)
}
