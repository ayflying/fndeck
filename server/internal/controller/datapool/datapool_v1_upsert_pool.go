package datapool

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
)

func (c *ControllerV1) UpsertPool(ctx context.Context, req *v1.UpsertPoolReq) (*v1.UpsertPoolRes, error) {
	return c.svc.UpsertPool(ctx, req)
}
