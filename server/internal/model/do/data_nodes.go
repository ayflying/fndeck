// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// DataNodes is the golang structure of table data_nodes for DAO operations like Where/Data.
type DataNodes struct {
	g.Meta          `orm:"table:data_nodes, do:true"`
	Id              any         // 数据节点主键 ID
	PoolId          any         // 归属数据池 ID
	Name            any         // 数据节点名称（如 pg-243-01、redis-kv-01）
	EngineType      any         // 引擎类型：pg / redis
	Mode            any         // 部署形态：standalone / primary_replica / sentinel / cluster
	DsnCipher       any         // 主库或集群连接串 AES-256-GCM 密文
	ReadDsnCipher   any         // 可选只读副本连接串 AES-256-GCM 密文（PG 读写分离）
	ExtraJson       any         // 扩展配置 JSON（如 Redis Sentinel master_name 等）
	EndpointPreview any         // 脱敏后的主机端口摘要（绝不含密码，仅用于界面展示）
	Status          any         // 节点状态：online / offline / draining
	LastCheckAt     *gtime.Time // 最近一次连通性探测时间
	LastError       any         // 最近一次探测失败摘要
	CreatedAt       *gtime.Time // 创建时间
	UpdatedAt       *gtime.Time // 更新时间
	DeletedAt       *gtime.Time // 软删除时间
}
