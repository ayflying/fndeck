package datapool

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
)

func (c *ControllerV1) DeletePool(ctx context.Context, req *v1.DeletePoolReq) (*v1.DeletePoolRes, error) {
	if err := c.svc.DeletePool(ctx, req.Id); err != nil {
		return nil, err
	}
	return &v1.DeletePoolRes{Deleted: true}, nil
}
