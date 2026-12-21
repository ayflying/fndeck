package node

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
)

func (c *ControllerV1) DeletePool(ctx context.Context, req *v1.DeletePoolReq) (res *v1.DeletePoolRes, err error) {
	return c.nodeSvc.DeletePool(ctx, req.Id)
}
