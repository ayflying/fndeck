package admin

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/admin/v1"
)

func (c *ControllerV1) ListAuditLogs(ctx context.Context, req *v1.ListAuditLogsReq) (res *v1.ListAuditLogsRes, err error) {
	return c.svc.ListAuditLogs(ctx, req)
}
