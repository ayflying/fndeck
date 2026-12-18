package app

import (
	"context"

	"github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) AppKVDelete(ctx context.Context, req *v1.AppKVDeleteReq) (res *v1.AppKVDeleteRes, err error) {
	return c.appSvc.AppKVDelete(ctx, req)
}
