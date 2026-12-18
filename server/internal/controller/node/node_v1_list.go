package node

import (
	"context"

	"github.com/ayflying/fndeck/server/api/node/v1"
)

func (c *ControllerV1) List(ctx context.Context, req *v1.ListReq) (res *v1.ListRes, err error) {
	return c.nodeSvc.List(ctx, req)
}
