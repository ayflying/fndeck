package cloud

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/cloud/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
)

func (c *ControllerV1) ListAppFiles(ctx context.Context, req *v1.ListAppFilesReq) (res *v1.ListAppFilesRes, err error) {
	_, appRec, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}
	list, err := c.storageSvc.ListFiles(ctx, appRec.Id, req.Prefix, req.Limit)
	if err != nil {
		return nil, err
	}
	return &v1.ListAppFilesRes{
		Items:      list.Items,
		TotalCount: list.TotalCount,
		TotalBytes: list.TotalBytes,
	}, nil
}
