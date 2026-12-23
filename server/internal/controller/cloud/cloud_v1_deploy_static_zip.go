package cloud

import (
	"context"
	"encoding/base64"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/cloud/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/staticsite"
)

func (c *ControllerV1) DeployStaticZip(ctx context.Context, req *v1.DeployStaticZipReq) (res *v1.DeployStaticZipRes, err error) {
	ws, appRec, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	u, _ := bizctx.MustAuthUser(ctx)
	var uid int64
	if u != nil {
		uid = u.UserId
	}

	var (
		ver           *staticsite.SiteVersionView
		uploadRelPath string
	)
	if upID := strings.TrimSpace(req.UploadId); upID != "" {
		rawArchive, relPath, loadErr := c.artifactSvc.LoadUploadedArchive(ctx, appRec.Id, artifact.UploadTargetStatic, upID)
		if loadErr != nil {
			return nil, loadErr
		}
		uploadRelPath = relPath
		ver, err = c.staticSvc.DeployArchive(ctx, appRec.Id, uid, rawArchive, req.SpaFallback, req.Note)
	} else if rawB64 := strings.TrimSpace(req.ZipBase64); rawB64 != "" {
		if idx := strings.Index(rawB64, ","); idx >= 0 && strings.Contains(rawB64[:idx], "base64") {
			rawB64 = rawB64[idx+1:]
		}
		zipBytes, decErr := base64.StdEncoding.DecodeString(rawB64)
		if decErr != nil {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "zip_base64 解码失败："+decErr.Error())
		}
		ver, err = c.staticSvc.DeployZip(ctx, appRec.Id, uid, zipBytes, req.SpaFallback, req.Note)
	} else {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "请提供 upload_id 或 zip_base64 压缩包")
	}
	if err != nil {
		return nil, err
	}
	if uploadRelPath != "" {
		c.artifactSvc.DeleteUploadedArchive(ctx, uploadRelPath)
	}
	audit.Record(ctx, "app.static.deploy_zip", "app_static", ws.Slug+"/"+appRec.Slug, map[string]any{
		"version_no":   ver.VersionNo,
		"file_count":   ver.FileCount,
		"total_bytes":  ver.TotalBytes,
		"spa_fallback": ver.SpaFallback,
	})
	return &v1.DeployStaticZipRes{Version: *ver}, nil
}
