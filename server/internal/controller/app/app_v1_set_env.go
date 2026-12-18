package app

import (
	"context"

	"github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) SetEnv(ctx context.Context, req *v1.SetEnvReq) (res *v1.SetEnvRes, err error) {
	return c.appSvc.SetEnv(ctx, req)
}
