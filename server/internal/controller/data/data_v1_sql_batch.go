package data

import (
	"context"

	"github.com/ayflying/fndeck/server/api/data/v1"
)

func (c *ControllerV1) SQLBatch(ctx context.Context, req *v1.SQLBatchReq) (res *v1.SQLBatchRes, err error) {
	return c.dataSvc.SQLBatch(ctx, req)
}
