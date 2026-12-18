// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// Workspaces is the golang structure for table workspaces.
type Workspaces struct {
	Id          int64       `json:"id"            orm:"id"            description:"工作空间主键 ID"`                    // 工作空间主键 ID
	Slug        string      `json:"slug"          orm:"slug"          description:"空间唯一标识（用于泛域名第二段，小写字母/数字/连字符）"` // 空间唯一标识（用于泛域名第二段，小写字母/数字/连字符）
	Name        string      `json:"name"          orm:"name"          description:"空间显示名称"`                       // 空间显示名称
	OwnerUserId int64       `json:"owner_user_id" orm:"owner_user_id" description:"空间所有者用户 ID"`                   // 空间所有者用户 ID
	QuotaJson   string      `json:"quota_json"    orm:"quota_json"    description:"空间资源配额配置（JSONB）"`              // 空间资源配额配置（JSONB）
	CreatedAt   *gtime.Time `json:"created_at"    orm:"created_at"    description:"创建时间"`                         // 创建时间
	UpdatedAt   *gtime.Time `json:"updated_at"    orm:"updated_at"    description:"更新时间"`                         // 更新时间
	DeletedAt   *gtime.Time `json:"deleted_at"    orm:"deleted_at"    description:"软删除时间"`                        // 软删除时间
}
