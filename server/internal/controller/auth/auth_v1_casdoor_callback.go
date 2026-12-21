package auth

import (
	"context"

	"github.com/ayflying/fndeck/server/api/auth/v1"
)

func (c *ControllerV1) CasdoorCallback(ctx context.Context, req *v1.CasdoorCallbackReq) (res *v1.CasdoorCallbackRes, err error) {
	return c.authSvc.CasdoorCallback(ctx, req)
}
