package datapool

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
)

func (c *ControllerV1) DeleteNode(ctx context.Context, req *v1.DeleteNodeReq) (*v1.DeleteNodeRes, error) {
	if err := c.svc.DeleteNode(ctx, req.Id, req.KeepContainer, req.KeepVolume); err != nil {
		return nil, err
	}
	return &v1.DeleteNodeRes{Deleted: true}, nil
}
