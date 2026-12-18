package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) SaveS3(ctx context.Context, req *v1.SaveS3Req) (res *v1.SaveS3Res, err error) {
	return c.svc.SaveS3(ctx, req)
}
