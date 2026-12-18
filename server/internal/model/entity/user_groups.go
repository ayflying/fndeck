// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// UserGroups is the golang structure for table user_groups.
type UserGroups struct {
	Id             int64       `json:"id"             orm:"id"               ` // 用户组主键 ID
	Slug           string      `json:"slug"           orm:"slug"             ` // 用户组唯一短名（小写字母数字连字符）
	Name           string      `json:"name"           orm:"name"             ` // 用户组显示名称
	Description    string      `json:"description"    orm:"description"      ` // 用户组用途说明
	QuotaJson      string      `json:"quotaJson"      orm:"quota_json"       ` // 组配额模板 JSON（最大应用数、副本上限、CPU/内存、是否允许镜像与 PG）
	AllowedPoolIds string      `json:"allowedPoolIds" orm:"allowed_pool_ids" ` // 授权该用户组可调度的节点池 ID 数组
	CreatedAt      *gtime.Time `json:"createdAt"      orm:"created_at"       ` // 创建时间
	UpdatedAt      *gtime.Time `json:"updatedAt"      orm:"updated_at"       ` // 更新时间
	DeletedAt      *gtime.Time `json:"deletedAt"      orm:"deleted_at"       ` // 软删除时间
}
