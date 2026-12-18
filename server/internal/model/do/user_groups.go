// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// UserGroups is the golang structure of table user_groups for DAO operations like Where/Data.
type UserGroups struct {
	g.Meta         `orm:"table:user_groups, do:true"`
	Id             any         // 用户组主键 ID
	Slug           any         // 用户组唯一短名（小写字母数字连字符）
	Name           any         // 用户组显示名称
	Description    any         // 用户组用途说明
	QuotaJson      any         // 组配额模板 JSON（最大应用数、副本上限、CPU/内存、是否允许镜像与 PG）
	AllowedPoolIds any         // 授权该用户组可调度的节点池 ID 数组
	CreatedAt      *gtime.Time // 创建时间
	UpdatedAt      *gtime.Time // 更新时间
	DeletedAt      *gtime.Time // 软删除时间
}
