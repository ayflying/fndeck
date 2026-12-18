// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// Users is the golang structure for table users.
type Users struct {
	Id           int64       `json:"id"           orm:"id"            ` // 用户主键 ID
	Username     string      `json:"username"     orm:"username"      ` // 登录用户名（未删除唯一）
	Email        string      `json:"email"        orm:"email"         ` // 邮箱地址（未删除唯一）
	PasswordHash string      `json:"passwordHash" orm:"password_hash" ` // 密码单向哈希值
	DisplayName  string      `json:"displayName"  orm:"display_name"  ` // 用户显示昵称
	SystemRole   string      `json:"systemRole"   orm:"system_role"   ` // 系统级角色：super_admin / user
	Status       int         `json:"status"       orm:"status"        ` // 账号状态：1 正常、0 禁用
	LastLoginAt  *gtime.Time `json:"lastLoginAt"  orm:"last_login_at" ` // 最近登录时间
	CreatedAt    *gtime.Time `json:"createdAt"    orm:"created_at"    ` // 创建时间
	UpdatedAt    *gtime.Time `json:"updatedAt"    orm:"updated_at"    ` // 更新时间
	DeletedAt    *gtime.Time `json:"deletedAt"    orm:"deleted_at"    ` // 软删除时间
}
