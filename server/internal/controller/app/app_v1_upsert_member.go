package app

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) UpsertMember(ctx context.Context, req *v1.UpsertMemberReq) (res *v1.UpsertMemberRes, err error) {
	return c.appSvc.UpsertMember(ctx, req)
}
