// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// NodePools is the golang structure for table node_pools.
type NodePools struct {
	Id                int64       `json:"id"                orm:"id"                  ` // 节点池主键 ID
	Slug              string      `json:"slug"              orm:"slug"                ` // 节点池唯一标识（如 public-k3s、private-docker）
	Name              string      `json:"name"              orm:"name"                ` // 节点池显示名称
	DriverType        string      `json:"driverType"        orm:"driver_type"         ` // 底层驱动类型：k3s-knative / docker
	Visibility        string      `json:"visibility"        orm:"visibility"          ` // 可见策略：public / whitelist / admin_only
	AllowedWorkspaces string      `json:"allowedWorkspaces" orm:"allowed_workspaces"  ` // 白名单空间 ID 数组（visibility=whitelist 时生效）
	DefaultLimitsJson string      `json:"defaultLimitsJson" orm:"default_limits_json" ` // 默认单应用资源上限（CPU、内存、最大副本、超时）
	CreatedAt         *gtime.Time `json:"createdAt"         orm:"created_at"          ` // 创建时间
	UpdatedAt         *gtime.Time `json:"updatedAt"         orm:"updated_at"          ` // 更新时间
	DeletedAt         *gtime.Time `json:"deletedAt"         orm:"deleted_at"          ` // 软删除时间
}
