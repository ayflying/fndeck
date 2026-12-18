// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// UserGroupMembers is the golang structure for table user_group_members.
type UserGroupMembers struct {
	Id        int64       `json:"id"         orm:"id"         description:"关联记录主键 ID"` // 关联记录主键 ID
	GroupId   int64       `json:"group_id"   orm:"group_id"   description:"所属用户组 ID"`  // 所属用户组 ID
	UserId    int64       `json:"user_id"    orm:"user_id"    description:"成员用户 ID"`   // 成员用户 ID
	CreatedAt *gtime.Time `json:"created_at" orm:"created_at" description:"加入时间"`      // 加入时间
	UpdatedAt *gtime.Time `json:"updated_at" orm:"updated_at" description:"更新时间"`      // 更新时间
}
