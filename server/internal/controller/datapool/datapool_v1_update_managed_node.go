package datapool

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
)

func (c *ControllerV1) UpdateManagedNode(ctx context.Context, req *v1.UpdateManagedNodeReq) (*v1.UpdateManagedNodeRes, error) {
	return c.svc.UpdateManagedNode(ctx, req)
}
