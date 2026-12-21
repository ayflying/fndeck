// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// DataNodes is the golang structure for table data_nodes.
type DataNodes struct {
	Id              int64       `json:"id"               orm:"id"               description:"数据节点主键 ID"`                                              // 数据节点主键 ID
	PoolId          int64       `json:"pool_id"          orm:"pool_id"          description:"归属数据池 ID"`                                               // 归属数据池 ID
	Name            string      `json:"name"             orm:"name"             description:"数据节点名称（如 pg-243-01、redis-kv-01）"`                        // 数据节点名称（如 pg-243-01、redis-kv-01）
	EngineType      string      `json:"engine_type"      orm:"engine_type"      description:"引擎类型：pg / redis"`                                        // 引擎类型：pg / redis
	Mode            string      `json:"mode"             orm:"mode"             description:"部署形态：standalone / primary_replica / sentinel / cluster"` // 部署形态：standalone / primary_replica / sentinel / cluster
	DsnCipher       string      `json:"dsn_cipher"       orm:"dsn_cipher"       description:"主库或集群连接串 AES-256-GCM 密文"`                                // 主库或集群连接串 AES-256-GCM 密文
	ReadDsnCipher   string      `json:"read_dsn_cipher"  orm:"read_dsn_cipher"  description:"可选只读副本连接串 AES-256-GCM 密文（PG 读写分离）"`                      // 可选只读副本连接串 AES-256-GCM 密文（PG 读写分离）
	ExtraJson       string      `json:"extra_json"       orm:"extra_json"       description:"扩展配置 JSON（如 Redis Sentinel master_name 等）"`              // 扩展配置 JSON（如 Redis Sentinel master_name 等）
	EndpointPreview string      `json:"endpoint_preview" orm:"endpoint_preview" description:"脱敏后的主机端口摘要（绝不含密码，仅用于界面展示）"`                              // 脱敏后的主机端口摘要（绝不含密码，仅用于界面展示）
	Status          string      `json:"status"           orm:"status"           description:"节点状态：online / offline / draining"`                       // 节点状态：online / offline / draining
	LastCheckAt     *gtime.Time `json:"last_check_at"    orm:"last_check_at"    description:"最近一次连通性探测时间"`                                            // 最近一次连通性探测时间
	LastError       string      `json:"last_error"       orm:"last_error"       description:"最近一次探测失败摘要"`                                             // 最近一次探测失败摘要
	CreatedAt       *gtime.Time `json:"created_at"       orm:"created_at"       description:"创建时间"`                                                   // 创建时间
	UpdatedAt       *gtime.Time `json:"updated_at"       orm:"updated_at"       description:"更新时间"`                                                   // 更新时间
	DeletedAt       *gtime.Time `json:"deleted_at"       orm:"deleted_at"       description:"软删除时间"`                                                  // 软删除时间
}
