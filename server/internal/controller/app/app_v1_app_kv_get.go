package app

import (
	"context"

	"github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) AppKVGet(ctx context.Context, req *v1.AppKVGetReq) (res *v1.AppKVGetRes, err error) {
	return c.appSvc.AppKVGet(ctx, req)
}
