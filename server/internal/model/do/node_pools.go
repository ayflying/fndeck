// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// NodePools is the golang structure of table node_pools for DAO operations like Where/Data.
type NodePools struct {
	g.Meta             `orm:"table:node_pools, do:true"`
	Id                 any         // 节点池主键 ID
	Slug               any         // 节点池唯一标识（如 public-k3s、private-docker）
	Name               any         // 节点池显示名称
	DriverType         any         // 底层驱动类型：k3s-knative / docker
	Visibility         any         // 可见策略：public / whitelist / admin_only
	AllowedWorkspaces  any         // 白名单空间 ID 数组（visibility=whitelist 时生效）
	DefaultLimitsJson  any         // 默认单应用资源上限（CPU、内存、最大副本、超时）
	CreatedAt          *gtime.Time // 创建时间
	UpdatedAt          *gtime.Time // 更新时间
	DeletedAt          *gtime.Time // 软删除时间
	DefaultPgPoolId    any         // 默认关联的 PG 数据池 ID（0 表示跟随平台默认 PG 池）
	DefaultRedisPoolId any         // 默认关联的 Redis 数据池 ID（0 表示跟随平台默认 Redis 池）
}
