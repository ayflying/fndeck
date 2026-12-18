package app

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) DeleteDomain(ctx context.Context, req *v1.DeleteDomainReq) (res *v1.DeleteDomainRes, err error) {
	return c.appSvc.DeleteDomain(ctx, req)
}
