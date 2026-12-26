package app

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) ListMembers(ctx context.Context, req *v1.ListMembersReq) (res *v1.ListMembersRes, err error) {
	return c.appSvc.ListMembers(ctx, req)
}
