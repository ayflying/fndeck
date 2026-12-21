package datapool

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
)

func (c *ControllerV1) JoinMember(ctx context.Context, req *v1.JoinMemberReq) (*v1.JoinMemberRes, error) {
	return c.svc.JoinMember(ctx, req)
}
