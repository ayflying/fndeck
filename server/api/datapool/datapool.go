// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package datapool

import (
	"context"

	"github.com/ayflying/fndeck/server/api/datapool/v1"
)

type IDatapoolV1 interface {
	List(ctx context.Context, req *v1.ListReq) (res *v1.ListRes, err error)
	UpsertPool(ctx context.Context, req *v1.UpsertPoolReq) (res *v1.UpsertPoolRes, err error)
	DeletePool(ctx context.Context, req *v1.DeletePoolReq) (res *v1.DeletePoolRes, err error)
	CreateNode(ctx context.Context, req *v1.CreateNodeReq) (res *v1.CreateNodeRes, err error)
	UpdateNode(ctx context.Context, req *v1.UpdateNodeReq) (res *v1.UpdateNodeRes, err error)
	DeleteNode(ctx context.Context, req *v1.DeleteNodeReq) (res *v1.DeleteNodeRes, err error)
	TestNode(ctx context.Context, req *v1.TestNodeReq) (res *v1.TestNodeRes, err error)
	MemberCompose(ctx context.Context, req *v1.MemberComposeReq) (res *v1.MemberComposeRes, err error)
	JoinMember(ctx context.Context, req *v1.JoinMemberReq) (res *v1.JoinMemberRes, err error)
	DetailNode(ctx context.Context, req *v1.DetailNodeReq) (res *v1.DetailNodeRes, err error)
	RemoveMember(ctx context.Context, req *v1.RemoveMemberReq) (res *v1.RemoveMemberRes, err error)
	SwitchRole(ctx context.Context, req *v1.SwitchRoleReq) (res *v1.SwitchRoleRes, err error)
	ProvisionNode(ctx context.Context, req *v1.ProvisionNodeReq) (res *v1.ProvisionNodeRes, err error)
	ProvisionMember(ctx context.Context, req *v1.ProvisionMemberReq) (res *v1.ProvisionMemberRes, err error)
	UpdateManagedNode(ctx context.Context, req *v1.UpdateManagedNodeReq) (res *v1.UpdateManagedNodeRes, err error)
	MigrateNodeApps(ctx context.Context, req *v1.MigrateNodeAppsReq) (res *v1.MigrateNodeAppsRes, err error)
	ListNodeMigrations(ctx context.Context, req *v1.ListNodeMigrationsReq) (res *v1.ListNodeMigrationsRes, err error)
}
