package data

import (
	"context"

	"github.com/ayflying/fndeck/server/api/data/v1"
)

func (c *ControllerV1) SQLQuery(ctx context.Context, req *v1.SQLQueryReq) (res *v1.SQLQueryRes, err error) {
	return c.dataSvc.SQLQuery(ctx, req)
}
