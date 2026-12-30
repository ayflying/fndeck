package node

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
)

func (c *ControllerV1) DeleteHub(ctx context.Context, req *v1.DeleteHubReq) (res *v1.DeleteHubRes, err error) {
	return c.nodeSvc.DeleteHub(ctx, req)
}
