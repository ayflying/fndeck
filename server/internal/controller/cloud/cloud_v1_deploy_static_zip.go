package cloud

import (
	"context"
	"encoding/base64"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/cloud/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

func (c *ControllerV1) DeployStaticZip(ctx context.Context, req *v1.DeployStaticZipReq) (res *v1.DeployStaticZipRes, err error) {
	ws, appRec, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	rawB64 := strings.TrimSpace(req.ZipBase64)
	if idx := strings.Index(rawB64, ","); idx >= 0 && strings.Contains(rawB64[:idx], "base64") {
		rawB64 = rawB64[idx+1:]
	}
	zipBytes, decErr := base64.StdEncoding.DecodeString(rawB64)
	if decErr != nil {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "zip_base64 解码失败："+decErr.Error())
	}
	u, _ := bizctx.MustAuthUser(ctx)
	var uid int64
	if u != nil {
		uid = u.UserId
	}
	ver, err := c.staticSvc.DeployZip(ctx, appRec.Id, uid, zipBytes, req.SpaFallback, req.Note)
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, "app.static.deploy_zip", "app_static", ws.Slug+"/"+appRec.Slug, map[string]any{
		"version_no":   ver.VersionNo,
		"file_count":   ver.FileCount,
		"total_bytes":  ver.TotalBytes,
		"spa_fallback": ver.SpaFallback,
	})
	return &v1.DeployStaticZipRes{Version: *ver}, nil
}
