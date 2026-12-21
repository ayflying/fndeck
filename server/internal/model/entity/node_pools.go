// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// NodePools is the golang structure for table node_pools.
type NodePools struct {
	Id                 int64       `json:"id"                    orm:"id"                    description:"节点池主键 ID"`                               // 节点池主键 ID
	Slug               string      `json:"slug"                  orm:"slug"                  description:"节点池唯一标识（如 public-k3s、private-docker）"`   // 节点池唯一标识（如 public-k3s、private-docker）
	Name               string      `json:"name"                  orm:"name"                  description:"节点池显示名称"`                                // 节点池显示名称
	DriverType         string      `json:"driver_type"           orm:"driver_type"           description:"底层驱动类型：k3s-knative / docker"`            // 底层驱动类型：k3s-knative / docker
	Visibility         string      `json:"visibility"            orm:"visibility"            description:"可见策略：public / whitelist / admin_only"`   // 可见策略：public / whitelist / admin_only
	AllowedWorkspaces  string      `json:"allowed_workspaces"    orm:"allowed_workspaces"    description:"白名单空间 ID 数组（visibility=whitelist 时生效）"`  // 白名单空间 ID 数组（visibility=whitelist 时生效）
	DefaultLimitsJson  string      `json:"default_limits_json"   orm:"default_limits_json"   description:"默认单应用资源上限（CPU、内存、最大副本、超时）"`              // 默认单应用资源上限（CPU、内存、最大副本、超时）
	CreatedAt          *gtime.Time `json:"created_at"            orm:"created_at"            description:"创建时间"`                                   // 创建时间
	UpdatedAt          *gtime.Time `json:"updated_at"            orm:"updated_at"            description:"更新时间"`                                   // 更新时间
	DeletedAt          *gtime.Time `json:"deleted_at"            orm:"deleted_at"            description:"软删除时间"`                                  // 软删除时间
	DefaultPgPoolId    int64       `json:"default_pg_pool_id"    orm:"default_pg_pool_id"    description:"默认关联的 PG 数据池 ID（0 表示跟随平台默认 PG 池）"`       // 默认关联的 PG 数据池 ID（0 表示跟随平台默认 PG 池）
	DefaultRedisPoolId int64       `json:"default_redis_pool_id" orm:"default_redis_pool_id" description:"默认关联的 Redis 数据池 ID（0 表示跟随平台默认 Redis 池）"` // 默认关联的 Redis 数据池 ID（0 表示跟随平台默认 Redis 池）
}
