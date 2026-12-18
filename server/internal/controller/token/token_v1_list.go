package token

import (
	"context"

	"github.com/ayflying/fndeck/server/api/token/v1"
)

func (c *ControllerV1) List(ctx context.Context, req *v1.ListReq) (res *v1.ListRes, err error) {
	return c.tokenSvc.List(ctx)
}
