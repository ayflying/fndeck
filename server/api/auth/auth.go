// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package auth

import (
	"context"

	"github.com/ayflying/fndeck/server/api/auth/v1"
)

type IAuthV1 interface {
	Register(ctx context.Context, req *v1.RegisterReq) (res *v1.RegisterRes, err error)
	Login(ctx context.Context, req *v1.LoginReq) (res *v1.LoginRes, err error)
	Me(ctx context.Context, req *v1.MeReq) (res *v1.MeRes, err error)
	UpdateProfile(ctx context.Context, req *v1.UpdateProfileReq) (res *v1.UpdateProfileRes, err error)
	UploadAvatar(ctx context.Context, req *v1.UploadAvatarReq) (res *v1.UploadAvatarRes, err error)
	AuthConfig(ctx context.Context, req *v1.AuthConfigReq) (res *v1.AuthConfigRes, err error)
	CasdoorAuthorize(ctx context.Context, req *v1.CasdoorAuthorizeReq) (res *v1.CasdoorAuthorizeRes, err error)
	CasdoorCallback(ctx context.Context, req *v1.CasdoorCallbackReq) (res *v1.CasdoorCallbackRes, err error)
}
