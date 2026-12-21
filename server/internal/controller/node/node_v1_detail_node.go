package node

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
)

func (c *ControllerV1) DetailNode(ctx context.Context, req *v1.DetailNodeReq) (*v1.DetailNodeRes, error) {
	return c.nodeSvc.DetailNode(ctx, req)
}
