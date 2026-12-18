package app

import (
	"context"

	"github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) DeployCode(ctx context.Context, req *v1.DeployCodeReq) (res *v1.DeployRes, err error) {
	return c.appSvc.DeployCode(ctx, req)
}
