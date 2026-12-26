package token

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/token/v1"
)

func (c *ControllerV1) Update(ctx context.Context, req *v1.UpdateReq) (res *v1.UpdateRes, err error) {
	return c.tokenSvc.Update(ctx, req)
}
