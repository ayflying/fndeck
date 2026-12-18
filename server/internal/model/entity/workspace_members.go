// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// WorkspaceMembers is the golang structure for table workspace_members.
type WorkspaceMembers struct {
	Id          int64       `json:"id"           orm:"id"           description:"成员关系主键 ID"`                                 // 成员关系主键 ID
	WorkspaceId int64       `json:"workspace_id" orm:"workspace_id" description:"所属工作空间 ID"`                                 // 所属工作空间 ID
	UserId      int64       `json:"user_id"      orm:"user_id"      description:"成员用户 ID"`                                   // 成员用户 ID
	Role        string      `json:"role"         orm:"role"         description:"空间角色：workspace_owner / developer / viewer"` // 空间角色：workspace_owner / developer / viewer
	CreatedAt   *gtime.Time `json:"created_at"   orm:"created_at"   description:"创建时间"`                                      // 创建时间
	UpdatedAt   *gtime.Time `json:"updated_at"   orm:"updated_at"   description:"更新时间"`                                      // 更新时间
	DeletedAt   *gtime.Time `json:"deleted_at"   orm:"deleted_at"   description:"软删除时间"`                                     // 软删除时间
}
