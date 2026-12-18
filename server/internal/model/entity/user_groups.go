// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// UserGroups is the golang structure for table user_groups.
type UserGroups struct {
	Id             int64       `json:"id"               orm:"id"               description:"用户组主键 ID"`                                 // 用户组主键 ID
	Slug           string      `json:"slug"             orm:"slug"             description:"用户组唯一短名（小写字母数字连字符）"`                       // 用户组唯一短名（小写字母数字连字符）
	Name           string      `json:"name"             orm:"name"             description:"用户组显示名称"`                                  // 用户组显示名称
	Description    string      `json:"description"      orm:"description"      description:"用户组用途说明"`                                  // 用户组用途说明
	QuotaJson      string      `json:"quota_json"       orm:"quota_json"       description:"组配额模板 JSON（最大应用数、副本上限、CPU/内存、是否允许镜像与 PG）"` // 组配额模板 JSON（最大应用数、副本上限、CPU/内存、是否允许镜像与 PG）
	AllowedPoolIds string      `json:"allowed_pool_ids" orm:"allowed_pool_ids" description:"授权该用户组可调度的节点池 ID 数组"`                      // 授权该用户组可调度的节点池 ID 数组
	CreatedAt      *gtime.Time `json:"created_at"       orm:"created_at"       description:"创建时间"`                                     // 创建时间
	UpdatedAt      *gtime.Time `json:"updated_at"       orm:"updated_at"       description:"更新时间"`                                     // 更新时间
	DeletedAt      *gtime.Time `json:"deleted_at"       orm:"deleted_at"       description:"软删除时间"`                                    // 软删除时间
}
