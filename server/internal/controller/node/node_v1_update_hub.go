package node

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
)

func (c *ControllerV1) UpdateHub(ctx context.Context, req *v1.UpdateHubReq) (res *v1.UpdateHubRes, err error) {
	return c.nodeSvc.UpdateHub(ctx, req)
}
