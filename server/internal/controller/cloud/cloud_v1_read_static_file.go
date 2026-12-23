package cloud

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/cloud/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
)

func (c *ControllerV1) ReadStaticFile(ctx context.Context, req *v1.ReadStaticFileReq) (res *v1.ReadStaticFileRes, err error) {
	_, appRec, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}
	file, err := c.staticSvc.ReadActiveFile(ctx, appRec.Id, req.FilePath)
	if err != nil {
		return nil, err
	}
	return &v1.ReadStaticFileRes{File: *file}, nil
}
