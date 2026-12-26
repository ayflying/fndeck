// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// AppMembers is the golang structure of table app_members for DAO operations like Where/Data.
type AppMembers struct {
	g.Meta    `orm:"table:app_members, do:true"`
	Id        any         // 主键 ID
	AppId     any         // 关联应用 ID（apps.id）
	UserId    any         // 协作者用户 ID（users.id）
	Role      any         // 应用协作角色：developer（开发与发版）/ viewer（只读查看）
	CreatedBy any         // 添加该协作者的操作人用户 ID
	CreatedAt *gtime.Time // 创建时间
	UpdatedAt *gtime.Time // 更新时间
	DeletedAt *gtime.Time // 软删除时间
}
