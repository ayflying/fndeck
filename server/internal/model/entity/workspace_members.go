// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// WorkspaceMembers is the golang structure for table workspace_members.
type WorkspaceMembers struct {
	Id          int64       `json:"id"          orm:"id"           ` // 成员关系主键 ID
	WorkspaceId int64       `json:"workspaceId" orm:"workspace_id" ` // 所属工作空间 ID
	UserId      int64       `json:"userId"      orm:"user_id"      ` // 成员用户 ID
	Role        string      `json:"role"        orm:"role"         ` // 空间角色：workspace_owner / developer / viewer
	CreatedAt   *gtime.Time `json:"createdAt"   orm:"created_at"   ` // 创建时间
	UpdatedAt   *gtime.Time `json:"updatedAt"   orm:"updated_at"   ` // 更新时间
	DeletedAt   *gtime.Time `json:"deletedAt"   orm:"deleted_at"   ` // 软删除时间
}
