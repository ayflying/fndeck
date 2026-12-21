// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// DataPools is the golang structure of table data_pools for DAO operations like Where/Data.
type DataPools struct {
	g.Meta            `orm:"table:data_pools, do:true"`
	Id                any         // 数据池主键 ID
	Slug              any         // 数据池唯一短名标识（如 nas-pg、lan-redis）
	Name              any         // 数据池显示名称
	EngineType        any         // 底层引擎类型：pg / redis
	Visibility        any         // 可见范围：public / whitelist / admin_only
	AllowedWorkspaces any         // 白名单工作空间 ID 列表（JSON 数组）
	IsDefault         any         // 是否为该引擎的平台默认数据池
	Note              any         // 数据池备注说明
	CreatedAt         *gtime.Time // 创建时间
	UpdatedAt         *gtime.Time // 更新时间
	DeletedAt         *gtime.Time // 软删除时间
}
