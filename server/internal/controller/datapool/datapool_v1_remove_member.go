package datapool

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
)

func (c *ControllerV1) RemoveMember(ctx context.Context, req *v1.RemoveMemberReq) (*v1.RemoveMemberRes, error) {
	return c.svc.RemoveMember(ctx, req)
}
