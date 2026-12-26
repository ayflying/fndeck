package workspace

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/workspace/v1"
)

func (c *ControllerV1) RemoveMember(ctx context.Context, req *v1.RemoveMemberReq) (res *v1.RemoveMemberRes, err error) {
	return c.wsSvc.RemoveMember(ctx, req)
}
