package cloud

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/cloud/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/audit"
)

func (c *ControllerV1) UpdateAppFileVisibility(ctx context.Context, req *v1.UpdateAppFileVisibilityReq) (res *v1.UpdateAppFileVisibilityRes, err error) {
	ws, appRec, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	item, err := c.storageSvc.SetPublic(ctx, appRec.Id, req.FilePath, req.IsPublic)
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, "app.file.visibility", "app_file", ws.Slug+"/"+appRec.Slug+"/"+item.FilePath, map[string]any{
		"is_public": item.IsPublic,
	})
	return &v1.UpdateAppFileVisibilityRes{File: *item}, nil
}
