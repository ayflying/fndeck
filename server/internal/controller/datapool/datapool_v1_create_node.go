package datapool

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
)

func (c *ControllerV1) CreateNode(ctx context.Context, req *v1.CreateNodeReq) (*v1.CreateNodeRes, error) {
	return c.svc.CreateNode(ctx, req)
}
