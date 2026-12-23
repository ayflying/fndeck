package app

import (
	"context"

	"github.com/ayflying/fndeck/server/api/app/v1"
)

func (c *ControllerV1) ReleaseFiles(ctx context.Context, req *v1.ReleaseFilesReq) (res *v1.ReleaseFilesRes, err error) {
	return c.appSvc.ReleaseFiles(ctx, req)
}
