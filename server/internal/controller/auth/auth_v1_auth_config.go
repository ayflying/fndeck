package auth

import (
	"context"

	"github.com/ayflying/fndeck/server/api/auth/v1"
)

func (c *ControllerV1) AuthConfig(ctx context.Context, req *v1.AuthConfigReq) (res *v1.AuthConfigRes, err error) {
	return c.authSvc.AuthConfig(ctx)
}
