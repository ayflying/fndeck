// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package cloud

import (
	"context"

	"github.com/ayflying/fndeck/server/api/cloud/v1"
)

type ICloudV1 interface {
	ListAppFiles(ctx context.Context, req *v1.ListAppFilesReq) (res *v1.ListAppFilesRes, err error)
	PrepareUpload(ctx context.Context, req *v1.PrepareUploadReq) (res *v1.PrepareUploadRes, err error)
	UploadAppFile(ctx context.Context, req *v1.UploadAppFileReq) (res *v1.UploadAppFileRes, err error)
	ReadTextFile(ctx context.Context, req *v1.ReadTextFileReq) (res *v1.ReadTextFileRes, err error)
	SaveTextFile(ctx context.Context, req *v1.SaveTextFileReq) (res *v1.SaveTextFileRes, err error)
	CreateTextFile(ctx context.Context, req *v1.CreateTextFileReq) (res *v1.CreateTextFileRes, err error)
	RenameAppFile(ctx context.Context, req *v1.RenameAppFileReq) (res *v1.RenameAppFileRes, err error)
	UpdateAppFileVisibility(ctx context.Context, req *v1.UpdateAppFileVisibilityReq) (res *v1.UpdateAppFileVisibilityRes, err error)
	SignAppFile(ctx context.Context, req *v1.SignAppFileReq) (res *v1.SignAppFileRes, err error)
	DeleteAppFile(ctx context.Context, req *v1.DeleteAppFileReq) (res *v1.DeleteAppFileRes, err error)
	ListStaticVersions(ctx context.Context, req *v1.ListStaticVersionsReq) (res *v1.ListStaticVersionsRes, err error)
	DeployStaticFiles(ctx context.Context, req *v1.DeployStaticFilesReq) (res *v1.DeployStaticFilesRes, err error)
	DeployStaticZip(ctx context.Context, req *v1.DeployStaticZipReq) (res *v1.DeployStaticZipRes, err error)
	ActivateStaticVersion(ctx context.Context, req *v1.ActivateStaticVersionReq) (res *v1.ActivateStaticVersionRes, err error)
	ClearStaticSite(ctx context.Context, req *v1.ClearStaticSiteReq) (res *v1.ClearStaticSiteRes, err error)
	ReadStaticFile(ctx context.Context, req *v1.ReadStaticFileReq) (res *v1.ReadStaticFileRes, err error)
	PatchStaticFiles(ctx context.Context, req *v1.PatchStaticFilesReq) (res *v1.PatchStaticFilesRes, err error)
}
