package datapool

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
)

func (c *ControllerV1) DetailNode(ctx context.Context, req *v1.DetailNodeReq) (*v1.DetailNodeRes, error) {
	return c.svc.DetailNode(ctx, req)
}
