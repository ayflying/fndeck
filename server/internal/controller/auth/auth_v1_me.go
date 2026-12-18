package auth

import (
	"context"

	"github.com/ayflying/fndeck/server/api/auth/v1"
)

func (c *ControllerV1) Me(ctx context.Context, req *v1.MeReq) (res *v1.MeRes, err error) {
	return c.authSvc.Me(ctx)
}
