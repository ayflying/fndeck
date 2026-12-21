package datapool

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
)

func (c *ControllerV1) ProvisionMember(ctx context.Context, req *v1.ProvisionMemberReq) (*v1.ProvisionMemberRes, error) {
	return c.svc.ProvisionMember(ctx, req)
}
