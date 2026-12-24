package cloud

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/cloud/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
)

func (c *ControllerV1) UploadAppFile(ctx context.Context, req *v1.UploadAppFileReq) (res *v1.UploadAppFileRes, err error) {
	ws, appRec, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	var (
		data          []byte
		uploadRelPath string
	)
	if uid := strings.TrimSpace(req.UploadId); uid != "" {
		raw, relPath, loadErr := c.artifactSvc.LoadUploadedArchive(ctx, appRec.Id, artifact.UploadTargetFile, uid)
		if loadErr != nil {
			return nil, loadErr
		}
		data = raw
		uploadRelPath = relPath
	} else if b64 := strings.TrimSpace(req.ContentBase64); b64 != "" {
		// 兼容前端 FileReader.readAsDataURL 可能携带的 data:xxx;base64, 前缀
		if idx := strings.Index(b64, ","); idx >= 0 && strings.Contains(b64[:idx], "base64") {
			b64 = b64[idx+1:]
		}
		decoded, decErr := base64.StdEncoding.DecodeString(b64)
		if decErr != nil {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "content_base64 解码失败："+decErr.Error())
		}
		data = decoded
	} else {
		data = []byte(req.ContentText)
	}
	if reason := billing.DefaultMeter().CheckCapacityIncoming(ctx, ws.OwnerUserId, appRec.Id, billing.CheckKindStorageUpload, int64(len(data))); reason != nil {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, reason.Message)
	}
	startedAt := time.Now()
	item, err := c.storageSvc.PutFile(ctx, appRec.Id, req.FilePath, data, req.ContentType, req.IsPublic)
	if err != nil {
		return nil, err
	}
	if uploadRelPath != "" {
		c.artifactSvc.DeleteUploadedArchive(ctx, uploadRelPath)
	}
	billing.DefaultMeter().RecordStorageUpload(ctx, appRec.Id, 1)
	telemetry.Default().RecordUsageEvent(telemetry.UsageEventRecord{
		UserID:      ws.OwnerUserId,
		WorkspaceID: ws.Id,
		AppID:       appRec.Id,
		Workspace:   ws.Slug,
		App:         appRec.Slug,
		Category:    telemetry.CategoryStorage,
		Operation:   "storage_upload",
		Target:      item.FilePath,
		Method:      http.MethodPost,
		Path:        "/files/upload",
		Status:      http.StatusOK,
		LatencyMs:   float64(time.Since(startedAt).Microseconds()) / 1000.0,
	})
	audit.Record(ctx, "app.file.upload", "app_file", ws.Slug+"/"+appRec.Slug+"/"+item.FilePath, map[string]any{
		"size_bytes": item.SizeBytes,
		"is_public":  item.IsPublic,
	})
	return &v1.UploadAppFileRes{File: *item}, nil
}
