// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// UserGroupMembers is the golang structure of table user_group_members for DAO operations like Where/Data.
type UserGroupMembers struct {
	g.Meta    `orm:"table:user_group_members, do:true"`
	Id        any         // 关联记录主键 ID
	GroupId   any         // 所属用户组 ID
	UserId    any         // 成员用户 ID
	CreatedAt *gtime.Time // 加入时间
	UpdatedAt *gtime.Time // 更新时间
}
