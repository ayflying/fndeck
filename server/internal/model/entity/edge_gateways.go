// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// EdgeGateways is the golang structure for table edge_gateways.
type EdgeGateways struct {
	Id              int64       `json:"id"                orm:"id"                description:"边缘网关主键 ID"`                                     // 边缘网关主键 ID
	GatewayUid      string      `json:"gateway_uid"       orm:"gateway_uid"       description:"网关全局唯一标识（握手 X-Gateway-ID）"`                     // 网关全局唯一标识（握手 X-Gateway-ID）
	Name            string      `json:"name"              orm:"name"              description:"网关备注名称"`                                        // 网关备注名称
	Region          string      `json:"region"            orm:"region"            description:"区域或分组标签（留空表示全局通用）"`                             // 区域或分组标签（留空表示全局通用）
	PublicUrl       string      `json:"public_url"        orm:"public_url"        description:"公网入口展示地址（供控制台运维查看与引导）"`                         // 公网入口展示地址（供控制台运维查看与引导）
	AgentWsUrl      string      `json:"agent_ws_url"      orm:"agent_ws_url"      description:"供算力节点 Agent 主动建立数据隧道的 WebSocket 地址"`            // 供算力节点 Agent 主动建立数据隧道的 WebSocket 地址
	PeerUrl         string      `json:"peer_url"          orm:"peer_url"          description:"可选跨网关兜底转发地址（HTTP/HTTPS）"`                       // 可选跨网关兜底转发地址（HTTP/HTTPS）
	TokenHash       string      `json:"token_hash"        orm:"token_hash"        description:"网关持久认证令牌 SHA-256 哈希"`                           // 网关持久认证令牌 SHA-256 哈希
	Weight          int         `json:"weight"            orm:"weight"            description:"调度权重（1~1000，越大优先级越高）"`                          // 调度权重（1~1000，越大优先级越高）
	MaxAgents       int         `json:"max_agents"        orm:"max_agents"        description:"允许接入的最大 Agent 隧道数（0 表示不限）"`                     // 允许接入的最大 Agent 隧道数（0 表示不限）
	Status          string      `json:"status"            orm:"status"            description:"网关运行状态：online / offline / draining / disabled"` // 网关运行状态：online / offline / draining / disabled
	Draining        bool        `json:"draining"          orm:"draining"          description:"是否处于排空维护模式（true 时 /health 返回 503 且摘除新隧道分配）"`    // 是否处于排空维护模式（true 时 /health 返回 503 且摘除新隧道分配）
	ConnectedAgents int         `json:"connected_agents"  orm:"connected_agents"  description:"当前已连入该网关的 Agent 隧道数"`                           // 当前已连入该网关的 Agent 隧道数
	ActiveConns     int         `json:"active_conns"      orm:"active_conns"      description:"当前活跃公网连接数"`                                     // 当前活跃公网连接数
	BlockedIpsCount int         `json:"blocked_ips_count" orm:"blocked_ips_count" description:"当前边缘生效的联防封禁 IP 数"`                              // 当前边缘生效的联防封禁 IP 数
	Version         string      `json:"version"           orm:"version"           description:"边缘网关程序版本号"`                                     // 边缘网关程序版本号
	Arch            string      `json:"arch"              orm:"arch"              description:"CPU 架构：amd64 / arm64"`                          // CPU 架构：amd64 / arm64
	MetricsJson     string      `json:"metrics_json"      orm:"metrics_json"      description:"最近心跳上报的流量、拦截、排队队列与主机指标概览（JSONB）"`               // 最近心跳上报的流量、拦截、排队队列与主机指标概览（JSONB）
	LastHeartbeatAt *gtime.Time `json:"last_heartbeat_at" orm:"last_heartbeat_at" description:"最近心跳上报时间"`                                      // 最近心跳上报时间
	CreatedAt       *gtime.Time `json:"created_at"        orm:"created_at"        description:"创建时间"`                                          // 创建时间
	UpdatedAt       *gtime.Time `json:"updated_at"        orm:"updated_at"        description:"更新时间"`                                          // 更新时间
	DeletedAt       *gtime.Time `json:"deleted_at"        orm:"deleted_at"        description:"软删除时间"`                                         // 软删除时间
}
