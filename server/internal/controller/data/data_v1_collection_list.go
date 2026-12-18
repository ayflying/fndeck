package data

import (
	"context"

	"github.com/ayflying/fndeck/server/api/data/v1"
)

func (c *ControllerV1) CollectionList(ctx context.Context, req *v1.CollectionListReq) (res *v1.CollectionListRes, err error) {
	return c.dataSvc.CollectionList(ctx, req)
}
