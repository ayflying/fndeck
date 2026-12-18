// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// Workspaces is the golang structure for table workspaces.
type Workspaces struct {
	Id          int64       `json:"id"          orm:"id"            ` // 工作空间主键 ID
	Slug        string      `json:"slug"        orm:"slug"          ` // 空间唯一标识（用于泛域名第二段，小写字母/数字/连字符）
	Name        string      `json:"name"        orm:"name"          ` // 空间显示名称
	OwnerUserId int64       `json:"ownerUserId" orm:"owner_user_id" ` // 空间所有者用户 ID
	QuotaJson   string      `json:"quotaJson"   orm:"quota_json"    ` // 空间资源配额配置（JSONB）
	CreatedAt   *gtime.Time `json:"createdAt"   orm:"created_at"    ` // 创建时间
	UpdatedAt   *gtime.Time `json:"updatedAt"   orm:"updated_at"    ` // 更新时间
	DeletedAt   *gtime.Time `json:"deletedAt"   orm:"deleted_at"    ` // 软删除时间
}
