// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package workspace

import (
	"context"

	"github.com/ayflying/fndeck/server/api/workspace/v1"
)

type IWorkspaceV1 interface {
	List(ctx context.Context, req *v1.ListReq) (res *v1.ListRes, err error)
	Create(ctx context.Context, req *v1.CreateReq) (res *v1.CreateRes, err error)
	ListMembers(ctx context.Context, req *v1.ListMembersReq) (res *v1.ListMembersRes, err error)
	UpsertMember(ctx context.Context, req *v1.UpsertMemberReq) (res *v1.UpsertMemberRes, err error)
	RemoveMember(ctx context.Context, req *v1.RemoveMemberReq) (res *v1.RemoveMemberRes, err error)
	SearchUsers(ctx context.Context, req *v1.SearchUsersReq) (res *v1.SearchUsersRes, err error)
}
