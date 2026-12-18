// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// WorkspaceMembers is the golang structure of table workspace_members for DAO operations like Where/Data.
type WorkspaceMembers struct {
	g.Meta      `orm:"table:workspace_members, do:true"`
	Id          any         // 成员关系主键 ID
	WorkspaceId any         // 所属工作空间 ID
	UserId      any         // 成员用户 ID
	Role        any         // 空间角色：workspace_owner / developer / viewer
	CreatedAt   *gtime.Time // 创建时间
	UpdatedAt   *gtime.Time // 更新时间
	DeletedAt   *gtime.Time // 软删除时间
}
