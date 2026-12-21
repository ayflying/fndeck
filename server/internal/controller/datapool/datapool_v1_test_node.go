package datapool

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
)

func (c *ControllerV1) TestNode(ctx context.Context, req *v1.TestNodeReq) (*v1.TestNodeRes, error) {
	return c.svc.TestNode(ctx, req)
}
