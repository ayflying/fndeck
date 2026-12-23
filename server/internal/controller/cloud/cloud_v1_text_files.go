package cloud

import (
	"context"
	v1 "github.com/ayflying/fndeck/server/api/cloud/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
)

func (c *ControllerV1) ReadTextFile(ctx context.Context, req *v1.ReadTextFileReq) (*v1.ReadTextFileRes, error) {
	_, app, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}
	file, content, err := c.storageSvc.ReadTextFile(ctx, app.Id, req.FilePath)
	if err != nil {
		return nil, err
	}
	return &v1.ReadTextFileRes{File: *file, Content: content}, nil
}
func (c *ControllerV1) SaveTextFile(ctx context.Context, req *v1.SaveTextFileReq) (*v1.SaveTextFileRes, error) {
	_, app, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	file, err := c.storageSvc.SaveTextFile(ctx, app.Id, req.FilePath, req.Content, req.ContentType, req.IsPublic)
	if err != nil {
		return nil, err
	}
	return &v1.SaveTextFileRes{File: *file}, nil
}
func (c *ControllerV1) CreateTextFile(ctx context.Context, req *v1.CreateTextFileReq) (*v1.CreateTextFileRes, error) {
	_, app, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	file, err := c.storageSvc.CreateTextFile(ctx, app.Id, req.FilePath, req.ContentType, req.IsPublic)
	if err != nil {
		return nil, err
	}
	return &v1.CreateTextFileRes{File: *file}, nil
}
func (c *ControllerV1) RenameAppFile(ctx context.Context, req *v1.RenameAppFileReq) (*v1.RenameAppFileRes, error) {
	_, app, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	file, err := c.storageSvc.RenameFile(ctx, app.Id, req.FilePath, req.NewFilePath)
	if err != nil {
		return nil, err
	}
	return &v1.RenameAppFileRes{File: *file}, nil
}
