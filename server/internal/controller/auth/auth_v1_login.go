package auth

import (
	"context"

	"github.com/ayflying/fndeck/server/api/auth/v1"
)

func (c *ControllerV1) Login(ctx context.Context, req *v1.LoginReq) (res *v1.LoginRes, err error) {
	return c.authSvc.Login(ctx, req)
}
