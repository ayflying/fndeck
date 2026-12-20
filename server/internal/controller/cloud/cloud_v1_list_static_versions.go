package cloud

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/cloud/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
)

func (c *ControllerV1) ListStaticVersions(ctx context.Context, req *v1.ListStaticVersionsReq) (res *v1.ListStaticVersionsRes, err error) {
	_, appRec, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}
	versions, err := c.staticSvc.ListVersions(ctx, appRec.Id)
	if err != nil {
		return nil, err
	}
	return &v1.ListStaticVersionsRes{Versions: versions}, nil
}
