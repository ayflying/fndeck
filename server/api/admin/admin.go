// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package admin

import (
	"context"

	"github.com/ayflying/fndeck/server/api/admin/v1"
)

type IAdminV1 interface {
	Dashboard(ctx context.Context, req *v1.DashboardReq) (res *v1.DashboardRes, err error)
	ListUsers(ctx context.Context, req *v1.ListUsersReq) (res *v1.ListUsersRes, err error)
	CreateUser(ctx context.Context, req *v1.CreateUserReq) (res *v1.CreateUserRes, err error)
	UpdateUser(ctx context.Context, req *v1.UpdateUserReq) (res *v1.UpdateUserRes, err error)
	DeleteUser(ctx context.Context, req *v1.DeleteUserReq) (res *v1.DeleteUserRes, err error)
	ListGroups(ctx context.Context, req *v1.ListGroupsReq) (res *v1.ListGroupsRes, err error)
	CreateGroup(ctx context.Context, req *v1.CreateGroupReq) (res *v1.CreateGroupRes, err error)
	UpdateGroup(ctx context.Context, req *v1.UpdateGroupReq) (res *v1.UpdateGroupRes, err error)
	DeleteGroup(ctx context.Context, req *v1.DeleteGroupReq) (res *v1.DeleteGroupRes, err error)
	GetSettings(ctx context.Context, req *v1.GetSettingsReq) (res *v1.GetSettingsRes, err error)
	SaveOTLP(ctx context.Context, req *v1.SaveOTLPReq) (res *v1.SaveOTLPRes, err error)
	TestOTLP(ctx context.Context, req *v1.TestOTLPReq) (res *v1.TestOTLPRes, err error)
	SaveS3(ctx context.Context, req *v1.SaveS3Req) (res *v1.SaveS3Res, err error)
	TestS3(ctx context.Context, req *v1.TestS3Req) (res *v1.TestS3Res, err error)
	SaveGeneral(ctx context.Context, req *v1.SaveGeneralReq) (res *v1.SaveGeneralRes, err error)
	SaveAntiAbuse(ctx context.Context, req *v1.SaveAntiAbuseReq) (res *v1.SaveAntiAbuseRes, err error)
	SaveSecurity(ctx context.Context, req *v1.SaveSecurityReq) (res *v1.SaveSecurityRes, err error)
	ListSecurityBans(ctx context.Context, req *v1.ListSecurityBansReq) (res *v1.ListSecurityBansRes, err error)
	UnbanSecurityIP(ctx context.Context, req *v1.UnbanSecurityIPReq) (res *v1.UnbanSecurityIPRes, err error)
	SaveCasdoor(ctx context.Context, req *v1.SaveCasdoorReq) (res *v1.SaveCasdoorRes, err error)
	TestCasdoor(ctx context.Context, req *v1.TestCasdoorReq) (res *v1.TestCasdoorRes, err error)
	ListAuditLogs(ctx context.Context, req *v1.ListAuditLogsReq) (res *v1.ListAuditLogsRes, err error)
}
