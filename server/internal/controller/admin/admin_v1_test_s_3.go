package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) TestS3(ctx context.Context, req *v1.TestS3Req) (res *v1.TestS3Res, err error) {
	return c.svc.TestS3(ctx, req)
}
