package node

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/node/v1"
)

func (c *ControllerV1) DeleteNode(ctx context.Context, req *v1.DeleteNodeReq) (res *v1.DeleteNodeRes, err error) {
	if err = c.nodeSvc.DeleteNode(ctx, req.Id); err != nil {
		return nil, err
	}
	return &v1.DeleteNodeRes{Deleted: true}, nil
}
