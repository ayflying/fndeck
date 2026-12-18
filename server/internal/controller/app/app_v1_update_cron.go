package app

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) UpdateCron(ctx context.Context, req *v1.UpdateCronReq) (res *v1.UpdateCronRes, err error) {
	return c.appSvc.UpdateCron(ctx, req)
}
