package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) TestCasdoor(ctx context.Context, req *v1.TestCasdoorReq) (res *v1.TestCasdoorRes, err error) {
	return c.svc.TestCasdoor(ctx, req)
}
