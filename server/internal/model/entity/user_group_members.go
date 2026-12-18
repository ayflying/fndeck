// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// UserGroupMembers is the golang structure for table user_group_members.
type UserGroupMembers struct {
	Id        int64       `json:"id"        orm:"id"         ` // 关联记录主键 ID
	GroupId   int64       `json:"groupId"   orm:"group_id"   ` // 所属用户组 ID
	UserId    int64       `json:"userId"    orm:"user_id"    ` // 成员用户 ID
	CreatedAt *gtime.Time `json:"createdAt" orm:"created_at" ` // 加入时间
	UpdatedAt *gtime.Time `json:"updatedAt" orm:"updated_at" ` // 更新时间
}
