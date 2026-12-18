package token

import (
	"context"

	"github.com/ayflying/fndeck/server/api/token/v1"
)

func (c *ControllerV1) Create(ctx context.Context, req *v1.CreateReq) (res *v1.CreateRes, err error) {
	return c.tokenSvc.Create(ctx, req)
}
