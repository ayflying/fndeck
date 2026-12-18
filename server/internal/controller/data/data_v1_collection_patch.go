package data

import (
	"context"

	"github.com/ayflying/fndeck/server/api/data/v1"
)

func (c *ControllerV1) CollectionPatch(ctx context.Context, req *v1.CollectionPatchReq) (res *v1.CollectionPatchRes, err error) {
	return c.dataSvc.CollectionPatch(ctx, req)
}
