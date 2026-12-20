package cloud

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/cloud/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/audit"
)

func (c *ControllerV1) ClearStaticSite(ctx context.Context, req *v1.ClearStaticSiteReq) (res *v1.ClearStaticSiteRes, err error) {
	ws, appRec, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	if err = c.staticSvc.ClearStaticSite(ctx, appRec.Id); err != nil {
		return nil, err
	}
	audit.Record(ctx, "app.static.clear", "app_static", ws.Slug+"/"+appRec.Slug, nil)
	return &v1.ClearStaticSiteRes{Cleared: true}, nil
}
