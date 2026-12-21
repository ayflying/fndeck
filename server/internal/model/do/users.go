// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// Users is the golang structure of table users for DAO operations like Where/Data.
type Users struct {
	g.Meta       `orm:"table:users, do:true"`
	Id           any         // 用户主键 ID
	Username     any         // 登录用户名（未删除唯一）
	Email        any         // 邮箱地址（未删除唯一）
	PasswordHash any         // 密码单向哈希值
	DisplayName  any         // 用户显示昵称
	SystemRole   any         // 系统级角色：super_admin / user
	Status       any         // 账号状态：1 正常、0 禁用
	LastLoginAt  *gtime.Time // 最近登录时间
	CreatedAt    *gtime.Time // 创建时间
	UpdatedAt    *gtime.Time // 更新时间
	DeletedAt    *gtime.Time // 软删除时间
	AvatarUrl    any         // 用户头像地址（支持由 Casdoor 等外部单点登录自动同步）
}
