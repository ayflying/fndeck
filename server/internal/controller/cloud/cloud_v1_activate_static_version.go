package cloud

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/cloud/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/audit"
)

func (c *ControllerV1) ActivateStaticVersion(ctx context.Context, req *v1.ActivateStaticVersionReq) (res *v1.ActivateStaticVersionRes, err error) {
	ws, appRec, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	ver, err := c.staticSvc.ActivateVersion(ctx, appRec.Id, req.VersionId, req.SpaFallback)
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, "app.static.activate", "app_static", ws.Slug+"/"+appRec.Slug, map[string]any{
		"version_id":   ver.Id,
		"version_no":   ver.VersionNo,
		"spa_fallback": ver.SpaFallback,
	})
	return &v1.ActivateStaticVersionRes{Version: *ver}, nil
}
