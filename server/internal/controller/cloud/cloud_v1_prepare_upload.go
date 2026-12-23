package cloud

import (
	"context"
	"fmt"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/cloud/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
)

// PrepareUpload 为 Web 控制台签发短效一次性上传凭证（支持 code/static 压缩包与 file 普通大文件分片上传）。
func (c *ControllerV1) PrepareUpload(ctx context.Context, req *v1.PrepareUploadReq) (res *v1.PrepareUploadRes, err error) {
	_, appRec, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleDev, consts.ScopeAppsWrite)
	if err != nil {
		return nil, err
	}
	target, err := artifact.NormalizeUploadTarget(req.Target)
	if err != nil {
		return nil, err
	}
	if target == artifact.UploadTargetCode && appRec.Mode != consts.AppModeCode {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前应用为镜像轨道，不支持代码压缩包发版")
	}
	ticket, err := artifact.IssueUploadTicket(appRec.Id, target, artifact.DefaultUploadTTL)
	if err != nil {
		return nil, err
	}
	uploadURL := fmt.Sprintf("/internal/deploy-uploads/%s?app_id=%d&target=%s", ticket.UploadID, appRec.Id, target)
	return &v1.PrepareUploadRes{
		UploadId:              ticket.UploadID,
		UploadUrl:             uploadURL,
		AppId:                 appRec.Id,
		Target:                target,
		RecommendedChunkBytes: artifact.RecommendedUploadChunkBytes,
		MaxPartBytes:          artifact.MaxUploadPartBytes,
		MaxTotalBytes:         artifact.MaxUploadArchiveBytes,
		ExpiresAt:             ticket.ExpiresAt.Format(time.RFC3339),
	}, nil
}
