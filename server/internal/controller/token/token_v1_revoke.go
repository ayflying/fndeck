package token

import (
	"context"

	"github.com/ayflying/fndeck/server/api/token/v1"
)

func (c *ControllerV1) Revoke(ctx context.Context, req *v1.RevokeReq) (res *v1.RevokeRes, err error) {
	return c.tokenSvc.Revoke(ctx, req)
}
