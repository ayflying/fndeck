// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// Nodes is the golang structure of table nodes for DAO operations like Where/Data.
type Nodes struct {
	g.Meta           `orm:"table:nodes, do:true"`
	Id               any         // 节点主键 ID
	NodeUid          any         // 节点全局唯一标识（Agent 握手 X-Agent-ID）
	PoolId           any         // 归属节点池 ID
	Name             any         // 节点备注名称
	DriverType       any         // 节点驱动类型：k3s-knative / docker
	AgentTokenHash   any         // Agent 持久认证令牌 SHA-256 哈希
	DirectIngressUrl any         // 可选直连入口地址（空则走加密隧道转发）
	Status           any         // 节点在线状态：online / offline / draining
	Arch             any         // CPU 架构：amd64 / arm64
	MetricsJson      any         // 最近心跳上报的资源指标概览（JSONB）
	LastHeartbeatAt  *gtime.Time // 最近心跳上报时间
	CreatedAt        *gtime.Time // 创建时间
	UpdatedAt        *gtime.Time // 更新时间
	DeletedAt        *gtime.Time // 软删除时间
	Region           any         // 算力节点所属地域/机房分组标识（如 cn-east / hk / us-west，用于边缘网关与同区算力节点亲和调度）
}
