package cloud

import (
	"context"

	v1 "github.com/ayflying/fndeck/server/api/cloud/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
)

func (c *ControllerV1) SignAppFile(ctx context.Context, req *v1.SignAppFileReq) (res *v1.SignAppFileRes, err error) {
	_, appRec, err := c.resolveApp(ctx, req.Ws, req.App, consts.WorkspaceRoleViewer, consts.ScopeAppsRead)
	if err != nil {
		return nil, err
	}
	meta, err := c.storageSvc.GetFileMeta(ctx, appRec.Id, req.FilePath)
	if err != nil {
		return nil, err
	}
	signedURL, exp := c.storageSvc.SignFilePath(appRec.Id, meta.FilePath, req.TTLSec)
	return &v1.SignAppFileRes{
		SignedURL:   signedURL,
		ExpiresUnix: exp,
	}, nil
}
