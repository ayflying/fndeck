// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// NodesDao is the data access object for the table nodes.
type NodesDao struct {
	table    string             // table is the underlying table name of the DAO.
	group    string             // group is the database configuration group name of the current DAO.
	columns  NodesColumns       // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler // handlers for customized model modification.
}

// NodesColumns defines and stores column names for the table nodes.
type NodesColumns struct {
	Id               string // 节点主键 ID
	NodeUid          string // 节点全局唯一标识（Agent 握手 X-Agent-ID）
	PoolId           string // 归属节点池 ID
	Name             string // 节点备注名称
	DriverType       string // 节点驱动类型：k3s-knative / docker
	AgentTokenHash   string // Agent 持久认证令牌 SHA-256 哈希
	DirectIngressUrl string // 可选直连入口地址（空则走加密隧道转发）
	Status           string // 节点在线状态：online / offline / draining
	Arch             string // CPU 架构：amd64 / arm64
	MetricsJson      string // 最近心跳上报的资源指标概览（JSONB）
	LastHeartbeatAt  string // 最近心跳上报时间
	CreatedAt        string // 创建时间
	UpdatedAt        string // 更新时间
	DeletedAt        string // 软删除时间
	Region           string // 算力节点所属地域/机房分组标识（如 cn-east / hk / us-west，用于边缘网关与同区算力节点亲和调度）
}

// nodesColumns holds the columns for the table nodes.
var nodesColumns = NodesColumns{
	Id:               "id",
	NodeUid:          "node_uid",
	PoolId:           "pool_id",
	Name:             "name",
	DriverType:       "driver_type",
	AgentTokenHash:   "agent_token_hash",
	DirectIngressUrl: "direct_ingress_url",
	Status:           "status",
	Arch:             "arch",
	MetricsJson:      "metrics_json",
	LastHeartbeatAt:  "last_heartbeat_at",
	CreatedAt:        "created_at",
	UpdatedAt:        "updated_at",
	DeletedAt:        "deleted_at",
	Region:           "region",
}

// NewNodesDao creates and returns a new DAO object for table data access.
func NewNodesDao(handlers ...gdb.ModelHandler) *NodesDao {
	return &NodesDao{
		group:    "default",
		table:    "nodes",
		columns:  nodesColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *NodesDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *NodesDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *NodesDao) Columns() NodesColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *NodesDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *NodesDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *NodesDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
