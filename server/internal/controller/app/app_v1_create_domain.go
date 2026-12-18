package app

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) CreateDomain(ctx context.Context, req *v1.CreateDomainReq) (res *v1.CreateDomainRes, err error) {
	return c.appSvc.CreateDomain(ctx, req)
}
