package app

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) RunCron(ctx context.Context, req *v1.RunCronReq) (res *v1.RunCronRes, err error) {
	return c.appSvc.RunCron(ctx, req)
}
