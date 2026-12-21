// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// DataPools is the golang structure for table data_pools.
type DataPools struct {
	Id                int64       `json:"id"                 orm:"id"                 description:"数据池主键 ID"`                             // 数据池主键 ID
	Slug              string      `json:"slug"               orm:"slug"               description:"数据池唯一短名标识（如 nas-pg、lan-redis）"`        // 数据池唯一短名标识（如 nas-pg、lan-redis）
	Name              string      `json:"name"               orm:"name"               description:"数据池显示名称"`                              // 数据池显示名称
	EngineType        string      `json:"engine_type"        orm:"engine_type"        description:"底层引擎类型：pg / redis"`                    // 底层引擎类型：pg / redis
	Visibility        string      `json:"visibility"         orm:"visibility"         description:"可见范围：public / whitelist / admin_only"` // 可见范围：public / whitelist / admin_only
	AllowedWorkspaces string      `json:"allowed_workspaces" orm:"allowed_workspaces" description:"白名单工作空间 ID 列表（JSON 数组）"`               // 白名单工作空间 ID 列表（JSON 数组）
	IsDefault         bool        `json:"is_default"         orm:"is_default"         description:"是否为该引擎的平台默认数据池"`                       // 是否为该引擎的平台默认数据池
	Note              string      `json:"note"               orm:"note"               description:"数据池备注说明"`                              // 数据池备注说明
	CreatedAt         *gtime.Time `json:"created_at"         orm:"created_at"         description:"创建时间"`                                 // 创建时间
	UpdatedAt         *gtime.Time `json:"updated_at"         orm:"updated_at"         description:"更新时间"`                                 // 更新时间
	DeletedAt         *gtime.Time `json:"deleted_at"         orm:"deleted_at"         description:"软删除时间"`                                // 软删除时间
}
