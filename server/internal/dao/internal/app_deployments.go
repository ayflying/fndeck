// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// AppDeploymentsDao is the data access object for the table app_deployments.
type AppDeploymentsDao struct {
	table    string                // table is the underlying table name of the DAO.
	group    string                // group is the database configuration group name of the current DAO.
	columns  AppDeploymentsColumns // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler    // handlers for customized model modification.
}

// AppDeploymentsColumns defines and stores column names for the table app_deployments.
type AppDeploymentsColumns struct {
	Id              string // 部署记录主键 ID
	AppId           string // 所属应用 ID
	NodeId          string // 承接该应用副本的算力节点 ID
	DesiredReplicas string // 本节点期望最低副本数
	MaxReplicas     string // 本节点允许自动扩容的最大副本数
	ReadyReplicas   string // 本节点当前运行就绪副本数（由心跳回写）
	ActiveConns     string // 本节点该应用当前在途活跃连接数（由心跳回写）
	Weight          string // 该节点后端路由权重（1~1000）
	Status          string // 节点部署状态：pending / running / sleeping / draining / error
	Draining        string // 是否处于排空下线中（true 时不再分配新请求与新长连接）
	EndpointsJson   string // 本节点各容器副本实时状态与本地端口映射清单（JSONB）
	LastSyncAt      string // 最近一次下发或心跳同步时间
	CreatedAt       string // 创建时间
	UpdatedAt       string // 更新时间
	DeletedAt       string // 软删除时间
}

// appDeploymentsColumns holds the columns for the table app_deployments.
var appDeploymentsColumns = AppDeploymentsColumns{
	Id:              "id",
	AppId:           "app_id",
	NodeId:          "node_id",
	DesiredReplicas: "desired_replicas",
	MaxReplicas:     "max_replicas",
	ReadyReplicas:   "ready_replicas",
	ActiveConns:     "active_conns",
	Weight:          "weight",
	Status:          "status",
	Draining:        "draining",
	EndpointsJson:   "endpoints_json",
	LastSyncAt:      "last_sync_at",
	CreatedAt:       "created_at",
	UpdatedAt:       "updated_at",
	DeletedAt:       "deleted_at",
}

// NewAppDeploymentsDao creates and returns a new DAO object for table data access.
func NewAppDeploymentsDao(handlers ...gdb.ModelHandler) *AppDeploymentsDao {
	return &AppDeploymentsDao{
		group:    "default",
		table:    "app_deployments",
		columns:  appDeploymentsColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *AppDeploymentsDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *AppDeploymentsDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *AppDeploymentsDao) Columns() AppDeploymentsColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *AppDeploymentsDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *AppDeploymentsDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *AppDeploymentsDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
