package datapool

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
)

func (c *ControllerV1) ProvisionNode(ctx context.Context, req *v1.ProvisionNodeReq) (*v1.ProvisionNodeRes, error) {
	return c.svc.ProvisionNode(ctx, req)
}
