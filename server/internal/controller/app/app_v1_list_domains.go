package app

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) ListDomains(ctx context.Context, req *v1.ListDomainsReq) (res *v1.ListDomainsRes, err error) {
	return c.appSvc.ListDomains(ctx, req)
}
