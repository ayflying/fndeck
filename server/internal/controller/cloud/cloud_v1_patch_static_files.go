package cloud

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/cloud/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/staticsite"
)

func (c *ControllerV1) PatchStaticFiles(ctx context.Context, req *v1.PatchStaticFilesReq) (res *v1.PatchStaticFilesRes, err error) {
	ws, appRec, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	u, _ := bizctx.MustAuthUser(ctx)
	var uid int64
	if u != nil {
		uid = u.UserId
	}
	ver, err := c.staticSvc.PatchActiveFiles(ctx, appRec.Id, uid, staticsite.PatchStaticFilesInput{
		Upsert:        req.Upsert,
		UpsertUploads: req.UpsertUploads,
		Delete:        req.Delete,
		Rename:        req.Rename,
		Note:          req.Note,
	})
	if err != nil {
		return nil, err
	}
	var verNo int
	if ver != nil {
		verNo = ver.VersionNo
	}
	audit.Record(ctx, "app.static.patch", "app_static", ws.Slug+"/"+appRec.Slug, map[string]any{
		"version_no":   verNo,
		"upsert_count": len(req.Upsert) + len(req.UpsertUploads),
		"delete_count": len(req.Delete),
		"rename_count": len(req.Rename),
	})
	return &v1.PatchStaticFilesRes{Version: ver}, nil
}
