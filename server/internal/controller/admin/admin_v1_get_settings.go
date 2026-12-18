package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) GetSettings(ctx context.Context, req *v1.GetSettingsReq) (res *v1.GetSettingsRes, err error) {
	return c.svc.GetSettings(ctx)
}
