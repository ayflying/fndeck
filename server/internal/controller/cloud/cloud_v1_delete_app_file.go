package cloud

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/cloud/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/audit"
)

func (c *ControllerV1) DeleteAppFile(ctx context.Context, req *v1.DeleteAppFileReq) (res *v1.DeleteAppFileRes, err error) {
	ws, appRec, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	if err = c.storageSvc.DeleteFile(ctx, appRec.Id, req.FilePath); err != nil {
		return nil, err
	}
	audit.Record(ctx, "app.file.delete", "app_file", ws.Slug+"/"+appRec.Slug+"/"+req.FilePath, nil)
	return &v1.DeleteAppFileRes{Deleted: true}, nil
}
