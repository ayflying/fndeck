package app

import (
	"context"

	"github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) DeployImage(ctx context.Context, req *v1.DeployImageReq) (res *v1.DeployRes, err error) {
	return c.appSvc.DeployImage(ctx, req)
}
