package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) SaveAntiAbuse(ctx context.Context, req *v1.SaveAntiAbuseReq) (res *v1.SaveAntiAbuseRes, err error) {
	return c.svc.SaveAntiAbuse(ctx, req)
}
