package app

import (
	"context"

	"github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) AppSQLQuery(ctx context.Context, req *v1.AppSQLQueryReq) (res *v1.AppSQLQueryRes, err error) {
	return c.appSvc.AppSQLQuery(ctx, req)
}
