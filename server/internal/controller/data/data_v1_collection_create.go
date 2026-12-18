package data

import (
	"context"

	"github.com/ayflying/fndeck/server/api/data/v1"
)

func (c *ControllerV1) CollectionCreate(ctx context.Context, req *v1.CollectionCreateReq) (res *v1.CollectionCreateRes, err error) {
	return c.dataSvc.CollectionCreate(ctx, req)
}
