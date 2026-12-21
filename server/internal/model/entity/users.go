// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// Users is the golang structure for table users.
type Users struct {
	Id           int64       `json:"id"            orm:"id"            description:"用户主键 ID"`                         // 用户主键 ID
	Username     string      `json:"username"      orm:"username"      description:"登录用户名（未删除唯一）"`                    // 登录用户名（未删除唯一）
	Email        string      `json:"email"         orm:"email"         description:"邮箱地址（未删除唯一）"`                     // 邮箱地址（未删除唯一）
	PasswordHash string      `json:"password_hash" orm:"password_hash" description:"密码单向哈希值"`                         // 密码单向哈希值
	DisplayName  string      `json:"display_name"  orm:"display_name"  description:"用户显示昵称"`                          // 用户显示昵称
	SystemRole   string      `json:"system_role"   orm:"system_role"   description:"系统级角色：super_admin / user"`        // 系统级角色：super_admin / user
	Status       int         `json:"status"        orm:"status"        description:"账号状态：1 正常、0 禁用"`                  // 账号状态：1 正常、0 禁用
	LastLoginAt  *gtime.Time `json:"last_login_at" orm:"last_login_at" description:"最近登录时间"`                          // 最近登录时间
	CreatedAt    *gtime.Time `json:"created_at"    orm:"created_at"    description:"创建时间"`                            // 创建时间
	UpdatedAt    *gtime.Time `json:"updated_at"    orm:"updated_at"    description:"更新时间"`                            // 更新时间
	DeletedAt    *gtime.Time `json:"deleted_at"    orm:"deleted_at"    description:"软删除时间"`                           // 软删除时间
	AvatarUrl    string      `json:"avatar_url"    orm:"avatar_url"    description:"用户头像地址（支持由 Casdoor 等外部单点登录自动同步）"` // 用户头像地址（支持由 Casdoor 等外部单点登录自动同步）
}
