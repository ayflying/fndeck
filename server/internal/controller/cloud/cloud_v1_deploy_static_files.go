package cloud

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/cloud/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) DeployStaticFiles(ctx context.Context, req *v1.DeployStaticFilesReq) (res *v1.DeployStaticFilesRes, err error) {
	ws, appRec, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	u, _ := bizctx.MustAuthUser(ctx)
	var uid int64
	if u != nil {
		uid = u.UserId
	}
	ver, err := c.staticSvc.DeployFiles(ctx, appRec.Id, uid, req.Files, req.SpaFallback, req.Note)
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, "app.static.deploy", "app_static", ws.Slug+"/"+appRec.Slug, map[string]any{
		"version_no":   ver.VersionNo,
		"file_count":   ver.FileCount,
		"total_bytes":  ver.TotalBytes,
		"spa_fallback": ver.SpaFallback,
	})
	return &v1.DeployStaticFilesRes{Version: *ver}, nil
}
