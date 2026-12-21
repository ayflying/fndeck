package datapool

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
)

func (c *ControllerV1) MemberCompose(ctx context.Context, req *v1.MemberComposeReq) (*v1.MemberComposeRes, error) {
	return c.svc.MemberCompose(ctx, req)
}
