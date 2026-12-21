package datapool

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
)

func (c *ControllerV1) UpdateNode(ctx context.Context, req *v1.UpdateNodeReq) (*v1.UpdateNodeRes, error) {
	return c.svc.UpdateNode(ctx, req)
}
