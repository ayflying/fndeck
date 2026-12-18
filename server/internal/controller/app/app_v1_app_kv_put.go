package app

import (
	"context"

	"github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) AppKVPut(ctx context.Context, req *v1.AppKVPutReq) (res *v1.AppKVPutRes, err error) {
	return c.appSvc.AppKVPut(ctx, req)
}
