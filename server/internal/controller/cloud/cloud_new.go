package cloud

import (
	"context"

	"github.com/ayflying/fndeck/server/api/cloud"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/appstorage"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	"github.com/ayflying/fndeck/server/internal/service/staticsite"
	svcWorkspace "github.com/ayflying/fndeck/server/internal/service/workspace"
)

type ControllerV1 struct {
	wsSvc       *svcWorkspace.Service
	storageSvc  *appstorage.Service
	staticSvc   *staticsite.Service
	artifactSvc *artifact.Service
}

func NewV1() cloud.ICloudV1 {
	return &ControllerV1{
		wsSvc:       svcWorkspace.New(),
		storageSvc:  appstorage.New(),
		staticSvc:   staticsite.New(),
		artifactSvc: artifact.New(),
	}
}

func (c *ControllerV1) resolveApp(ctx context.Context, wsSlug, appSlug, minRole, scope string) (*entity.Workspaces, *entity.Apps, error) {
	ws, appRec, _, err := c.wsSvc.RequireAppRole(ctx, wsSlug, appSlug, minRole, scope)
	if err != nil {
		return nil, nil, err
	}
	// 跨节点池迁移期间拦截云存储与静态托管的变更操作，只读查询正常放行
	if migrationguard.IsAppMigratingStatus(appRec.Status) && consts.WorkspaceRoleRank(minRole) >= consts.WorkspaceRoleRank(consts.WorkspaceRoleDev) {
		return nil, nil, migrationguard.ErrAppMigrating()
	}
	return ws, appRec, nil
}
