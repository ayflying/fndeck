package app

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) CreateCron(ctx context.Context, req *v1.CreateCronReq) (res *v1.CreateCronRes, err error) {
	return c.appSvc.CreateCron(ctx, req)
}
