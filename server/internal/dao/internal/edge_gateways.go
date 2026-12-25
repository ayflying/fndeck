// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// EdgeGatewaysDao is the data access object for the table edge_gateways.
type EdgeGatewaysDao struct {
	table    string              // table is the underlying table name of the DAO.
	group    string              // group is the database configuration group name of the current DAO.
	columns  EdgeGatewaysColumns // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler  // handlers for customized model modification.
}

// EdgeGatewaysColumns defines and stores column names for the table edge_gateways.
type EdgeGatewaysColumns struct {
	Id              string // 边缘网关主键 ID
	GatewayUid      string // 网关全局唯一标识（握手 X-Gateway-ID）
	Name            string // 网关备注名称
	Region          string // 区域或分组标签（留空表示全局通用）
	PublicUrl       string // 公网入口展示地址（供控制台运维查看与引导）
	AgentWsUrl      string // 供算力节点 Agent 主动建立数据隧道的 WebSocket 地址
	PeerUrl         string // 可选跨网关兜底转发地址（HTTP/HTTPS）
	TokenHash       string // 网关持久认证令牌 SHA-256 哈希
	Weight          string // 调度权重（1~1000，越大优先级越高）
	MaxAgents       string // 允许接入的最大 Agent 隧道数（0 表示不限）
	Status          string // 网关运行状态：online / offline / draining / disabled
	Draining        string // 是否处于排空维护模式（true 时 /health 返回 503 且摘除新隧道分配）
	ConnectedAgents string // 当前已连入该网关的 Agent 隧道数
	ActiveConns     string // 当前活跃公网连接数
	BlockedIpsCount string // 当前边缘生效的联防封禁 IP 数
	Version         string // 边缘网关程序版本号
	Arch            string // CPU 架构：amd64 / arm64
	MetricsJson     string // 最近心跳上报的流量、拦截、排队队列与主机指标概览（JSONB）
	LastHeartbeatAt string // 最近心跳上报时间
	CreatedAt       string // 创建时间
	UpdatedAt       string // 更新时间
	DeletedAt       string // 软删除时间
}

// edgeGatewaysColumns holds the columns for the table edge_gateways.
var edgeGatewaysColumns = EdgeGatewaysColumns{
	Id:              "id",
	GatewayUid:      "gateway_uid",
	Name:            "name",
	Region:          "region",
	PublicUrl:       "public_url",
	AgentWsUrl:      "agent_ws_url",
	PeerUrl:         "peer_url",
	TokenHash:       "token_hash",
	Weight:          "weight",
	MaxAgents:       "max_agents",
	Status:          "status",
	Draining:        "draining",
	ConnectedAgents: "connected_agents",
	ActiveConns:     "active_conns",
	BlockedIpsCount: "blocked_ips_count",
	Version:         "version",
	Arch:            "arch",
	MetricsJson:     "metrics_json",
	LastHeartbeatAt: "last_heartbeat_at",
	CreatedAt:       "created_at",
	UpdatedAt:       "updated_at",
	DeletedAt:       "deleted_at",
}

// NewEdgeGatewaysDao creates and returns a new DAO object for table data access.
func NewEdgeGatewaysDao(handlers ...gdb.ModelHandler) *EdgeGatewaysDao {
	return &EdgeGatewaysDao{
		group:    "default",
		table:    "edge_gateways",
		columns:  edgeGatewaysColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *EdgeGatewaysDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *EdgeGatewaysDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *EdgeGatewaysDao) Columns() EdgeGatewaysColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *EdgeGatewaysDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *EdgeGatewaysDao) Ctx(ctx context.Context) *gdb.Model {
	model := dao.DB().Model(dao.table)
	for _, handler := range dao.handlers {
		model = handler(model)
	}
	return model.Safe().Ctx(ctx)
}

// Transaction wraps the transaction logic using function f.
// It rolls back the transaction and returns the error if function f returns a non-nil error.
// It commits the transaction and returns nil if function f returns nil.
//
// Note: Do not commit or roll back the transaction in function f,
// as it is automatically handled by this function.
func (dao *EdgeGatewaysDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
