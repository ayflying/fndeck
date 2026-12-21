// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// NodePoolsDao is the data access object for the table node_pools.
type NodePoolsDao struct {
	table    string             // table is the underlying table name of the DAO.
	group    string             // group is the database configuration group name of the current DAO.
	columns  NodePoolsColumns   // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler // handlers for customized model modification.
}

// NodePoolsColumns defines and stores column names for the table node_pools.
type NodePoolsColumns struct {
	Id                 string // 节点池主键 ID
	Slug               string // 节点池唯一标识（如 public-k3s、private-docker）
	Name               string // 节点池显示名称
	DriverType         string // 底层驱动类型：k3s-knative / docker
	Visibility         string // 可见策略：public / whitelist / admin_only
	AllowedWorkspaces  string // 白名单空间 ID 数组（visibility=whitelist 时生效）
	DefaultLimitsJson  string // 默认单应用资源上限（CPU、内存、最大副本、超时）
	CreatedAt          string // 创建时间
	UpdatedAt          string // 更新时间
	DeletedAt          string // 软删除时间
	DefaultPgPoolId    string // 默认关联的 PG 数据池 ID（0 表示跟随平台默认 PG 池）
	DefaultRedisPoolId string // 默认关联的 Redis 数据池 ID（0 表示跟随平台默认 Redis 池）
}

// nodePoolsColumns holds the columns for the table node_pools.
var nodePoolsColumns = NodePoolsColumns{
	Id:                 "id",
	Slug:               "slug",
	Name:               "name",
	DriverType:         "driver_type",
	Visibility:         "visibility",
	AllowedWorkspaces:  "allowed_workspaces",
	DefaultLimitsJson:  "default_limits_json",
	CreatedAt:          "created_at",
	UpdatedAt:          "updated_at",
	DeletedAt:          "deleted_at",
	DefaultPgPoolId:    "default_pg_pool_id",
	DefaultRedisPoolId: "default_redis_pool_id",
}

// NewNodePoolsDao creates and returns a new DAO object for table data access.
func NewNodePoolsDao(handlers ...gdb.ModelHandler) *NodePoolsDao {
	return &NodePoolsDao{
		group:    "default",
		table:    "node_pools",
		columns:  nodePoolsColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *NodePoolsDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *NodePoolsDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *NodePoolsDao) Columns() NodePoolsColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *NodePoolsDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *NodePoolsDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *NodePoolsDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
