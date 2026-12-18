package app

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) DeleteCron(ctx context.Context, req *v1.DeleteCronReq) (res *v1.DeleteCronRes, err error) {
	return c.appSvc.DeleteCron(ctx, req)
}
