package app

import (
	"context"

	"github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) AccessLogs(ctx context.Context, req *v1.AccessLogsReq) (res *v1.AccessLogsRes, err error) {
	return c.appSvc.AccessLogs(ctx, req)
}
