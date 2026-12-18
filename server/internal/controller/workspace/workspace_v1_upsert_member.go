package workspace

import (
	"context"

	"github.com/ayflying/fndeck/server/api/workspace/v1"
)

func (c *ControllerV1) UpsertMember(ctx context.Context, req *v1.UpsertMemberReq) (res *v1.UpsertMemberRes, err error) {
	return c.wsSvc.UpsertMember(ctx, req)
}
