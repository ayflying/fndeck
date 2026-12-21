package node

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
)

func (c *ControllerV1) UpdateNode(ctx context.Context, req *v1.UpdateNodeReq) (res *v1.UpdateNodeRes, err error) {
	return c.nodeSvc.UpdateNode(ctx, req)
}
