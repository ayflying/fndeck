// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// EdgeGateways is the golang structure of table edge_gateways for DAO operations like Where/Data.
type EdgeGateways struct {
	g.Meta          `orm:"table:edge_gateways, do:true"`
	Id              any         // 边缘网关主键 ID
	GatewayUid      any         // 网关全局唯一标识（握手 X-Gateway-ID）
	Name            any         // 网关备注名称
	Region          any         // 区域或分组标签（留空表示全局通用）
	PublicUrl       any         // 公网入口展示地址（供控制台运维查看与引导）
	AgentWsUrl      any         // 供算力节点 Agent 主动建立数据隧道的 WebSocket 地址
	PeerUrl         any         // 可选跨网关兜底转发地址（HTTP/HTTPS）
	TokenHash       any         // 网关持久认证令牌 SHA-256 哈希
	Weight          any         // 调度权重（1~1000，越大优先级越高）
	MaxAgents       any         // 允许接入的最大 Agent 隧道数（0 表示不限）
	Status          any         // 网关运行状态：online / offline / draining / disabled
	Draining        any         // 是否处于排空维护模式（true 时 /health 返回 503 且摘除新隧道分配）
	ConnectedAgents any         // 当前已连入该网关的 Agent 隧道数
	ActiveConns     any         // 当前活跃公网连接数
	BlockedIpsCount any         // 当前边缘生效的联防封禁 IP 数
	Version         any         // 边缘网关程序版本号
	Arch            any         // CPU 架构：amd64 / arm64
	MetricsJson     any         // 最近心跳上报的流量、拦截、排队队列与主机指标概览（JSONB）
	LastHeartbeatAt *gtime.Time // 最近心跳上报时间
	CreatedAt       *gtime.Time // 创建时间
	UpdatedAt       *gtime.Time // 更新时间
	DeletedAt       *gtime.Time // 软删除时间
}
