package app

import (
	"context"

	"github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) AppKVList(ctx context.Context, req *v1.AppKVListReq) (res *v1.AppKVListRes, err error) {
	return c.appSvc.AppKVList(ctx, req)
}
