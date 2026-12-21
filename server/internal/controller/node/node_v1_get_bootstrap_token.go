package node

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
)

func (c *ControllerV1) GetBootstrapToken(ctx context.Context, req *v1.GetBootstrapTokenReq) (res *v1.GetBootstrapTokenRes, err error) {
	return c.nodeSvc.GetPendingBootstrapToken(ctx, req)
}
