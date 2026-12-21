package datapool

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
)

func (c *ControllerV1) SwitchRole(ctx context.Context, req *v1.SwitchRoleReq) (*v1.SwitchRoleRes, error) {
	return c.svc.SwitchRole(ctx, req)
}
