package auth

import (
	"context"

	"github.com/ayflying/fndeck/server/api/auth/v1"
)

func (c *ControllerV1) Register(ctx context.Context, req *v1.RegisterReq) (res *v1.RegisterRes, err error) {
	return c.authSvc.Register(ctx, req)
}
