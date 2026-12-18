package workspace

import (
	"context"

	"github.com/ayflying/fndeck/server/api/workspace/v1"
)

func (c *ControllerV1) ListMembers(ctx context.Context, req *v1.ListMembersReq) (res *v1.ListMembersRes, err error) {
	return c.wsSvc.ListMembers(ctx, req)
}
