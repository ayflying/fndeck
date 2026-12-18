// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// Nodes is the golang structure for table nodes.
type Nodes struct {
	Id               int64       `json:"id"               orm:"id"                 ` // 节点主键 ID
	NodeUid          string      `json:"nodeUid"          orm:"node_uid"           ` // 节点全局唯一标识（Agent 握手 X-Agent-ID）
	PoolId           int64       `json:"poolId"           orm:"pool_id"            ` // 归属节点池 ID
	Name             string      `json:"name"             orm:"name"               ` // 节点备注名称
	DriverType       string      `json:"driverType"       orm:"driver_type"        ` // 节点驱动类型：k3s-knative / docker
	AgentTokenHash   string      `json:"agentTokenHash"   orm:"agent_token_hash"   ` // Agent 持久认证令牌 SHA-256 哈希
	DirectIngressUrl string      `json:"directIngressUrl" orm:"direct_ingress_url" ` // 可选直连入口地址（空则走加密隧道转发）
	Status           string      `json:"status"           orm:"status"             ` // 节点在线状态：online / offline / draining
	Arch             string      `json:"arch"             orm:"arch"               ` // CPU 架构：amd64 / arm64
	MetricsJson      string      `json:"metricsJson"      orm:"metrics_json"       ` // 最近心跳上报的资源指标概览（JSONB）
	LastHeartbeatAt  *gtime.Time `json:"lastHeartbeatAt"  orm:"last_heartbeat_at"  ` // 最近心跳上报时间
	CreatedAt        *gtime.Time `json:"createdAt"        orm:"created_at"         ` // 创建时间
	UpdatedAt        *gtime.Time `json:"updatedAt"        orm:"updated_at"         ` // 更新时间
	DeletedAt        *gtime.Time `json:"deletedAt"        orm:"deleted_at"         ` // 软删除时间
}
