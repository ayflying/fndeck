package node

import (
	"context"

	"github.com/ayflying/fndeck/server/api/node/v1"
)

func (c *ControllerV1) UpsertPool(ctx context.Context, req *v1.UpsertPoolReq) (res *v1.UpsertPoolRes, err error) {
	return c.nodeSvc.UpsertPool(ctx, req)
}
