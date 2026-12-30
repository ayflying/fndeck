package node

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
)

func (c *ControllerV1) DrainHub(ctx context.Context, req *v1.DrainHubReq) (res *v1.DrainHubRes, err error) {
	return c.nodeSvc.DrainHub(ctx, req)
}
