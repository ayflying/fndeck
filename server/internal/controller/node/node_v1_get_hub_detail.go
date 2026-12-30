package node

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
)

func (c *ControllerV1) GetHubDetail(ctx context.Context, req *v1.GetHubDetailReq) (res *v1.GetHubDetailRes, err error) {
	return c.nodeSvc.GetHubDetail(ctx, req)
}
