// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// Nodes is the golang structure for table nodes.
type Nodes struct {
	Id               int64       `json:"id"                 orm:"id"                 description:"节点主键 ID"`                                                     // 节点主键 ID
	NodeUid          string      `json:"node_uid"           orm:"node_uid"           description:"节点全局唯一标识（Agent 握手 X-Agent-ID）"`                               // 节点全局唯一标识（Agent 握手 X-Agent-ID）
	PoolId           int64       `json:"pool_id"            orm:"pool_id"            description:"归属节点池 ID"`                                                    // 归属节点池 ID
	Name             string      `json:"name"               orm:"name"               description:"节点备注名称"`                                                      // 节点备注名称
	DriverType       string      `json:"driver_type"        orm:"driver_type"        description:"节点驱动类型：k3s-knative / docker"`                                 // 节点驱动类型：k3s-knative / docker
	AgentTokenHash   string      `json:"agent_token_hash"   orm:"agent_token_hash"   description:"Agent 持久认证令牌 SHA-256 哈希"`                                     // Agent 持久认证令牌 SHA-256 哈希
	DirectIngressUrl string      `json:"direct_ingress_url" orm:"direct_ingress_url" description:"可选直连入口地址（空则走加密隧道转发）"`                                         // 可选直连入口地址（空则走加密隧道转发）
	Status           string      `json:"status"             orm:"status"             description:"节点在线状态：online / offline / draining"`                          // 节点在线状态：online / offline / draining
	Arch             string      `json:"arch"               orm:"arch"               description:"CPU 架构：amd64 / arm64"`                                        // CPU 架构：amd64 / arm64
	MetricsJson      string      `json:"metrics_json"       orm:"metrics_json"       description:"最近心跳上报的资源指标概览（JSONB）"`                                        // 最近心跳上报的资源指标概览（JSONB）
	LastHeartbeatAt  *gtime.Time `json:"last_heartbeat_at"  orm:"last_heartbeat_at"  description:"最近心跳上报时间"`                                                    // 最近心跳上报时间
	CreatedAt        *gtime.Time `json:"created_at"         orm:"created_at"         description:"创建时间"`                                                        // 创建时间
	UpdatedAt        *gtime.Time `json:"updated_at"         orm:"updated_at"         description:"更新时间"`                                                        // 更新时间
	DeletedAt        *gtime.Time `json:"deleted_at"         orm:"deleted_at"         description:"软删除时间"`                                                       // 软删除时间
	Region           string      `json:"region"             orm:"region"             description:"算力节点所属地域/机房分组标识（如 cn-east / hk / us-west，用于边缘网关与同区算力节点亲和调度）"` // 算力节点所属地域/机房分组标识（如 cn-east / hk / us-west，用于边缘网关与同区算力节点亲和调度）
}
