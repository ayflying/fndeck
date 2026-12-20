package cloud

import (
	"context"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/api/cloud"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/appstorage"
	"github.com/ayflying/fndeck/server/internal/service/staticsite"
	svcWorkspace "github.com/ayflying/fndeck/server/internal/service/workspace"
)

type ControllerV1 struct {
	wsSvc      *svcWorkspace.Service
	storageSvc *appstorage.Service
	staticSvc  *staticsite.Service
}

func NewV1() cloud.ICloudV1 {
	return &ControllerV1{
		wsSvc:      svcWorkspace.New(),
		storageSvc: appstorage.New(),
		staticSvc:  staticsite.New(),
	}
}

func (c *ControllerV1) resolveApp(ctx context.Context, wsSlug, appSlug, minRole, scope string) (*entity.Workspaces, *entity.Apps, error) {
	ws, _, err := c.wsSvc.RequireWorkspaceRole(ctx, wsSlug, minRole, scope)
	if err != nil {
		return nil, nil, err
	}
	var appRec *entity.Apps
	if err = dao.Apps.Ctx(ctx).Where(do.Apps{
		WorkspaceId: ws.Id,
		Slug:        strings.ToLower(strings.TrimSpace(appSlug)),
	}).Scan(&appRec); err != nil {
		return nil, nil, gerror.Wrap(err, "查询目标应用失败")
	}
	if appRec == nil {
		return nil, nil, gerror.NewCode(gcode.CodeNotFound, "目标应用不存在")
	}
	return ws, appRec, nil
}
