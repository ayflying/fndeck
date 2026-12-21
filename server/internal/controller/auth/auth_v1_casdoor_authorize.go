package auth

import (
	"context"

	"github.com/ayflying/fndeck/server/api/auth/v1"
)

func (c *ControllerV1) CasdoorAuthorize(ctx context.Context, req *v1.CasdoorAuthorizeReq) (res *v1.CasdoorAuthorizeRes, err error) {
	return c.authSvc.CasdoorAuthorize(ctx, req)
}
