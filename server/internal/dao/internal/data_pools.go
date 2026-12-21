// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// DataPoolsDao is the data access object for the table data_pools.
type DataPoolsDao struct {
	table    string             // table is the underlying table name of the DAO.
	group    string             // group is the database configuration group name of the current DAO.
	columns  DataPoolsColumns   // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler // handlers for customized model modification.
}

// DataPoolsColumns defines and stores column names for the table data_pools.
type DataPoolsColumns struct {
	Id                string // 数据池主键 ID
	Slug              string // 数据池唯一短名标识（如 nas-pg、lan-redis）
	Name              string // 数据池显示名称
	EngineType        string // 底层引擎类型：pg / redis
	Visibility        string // 可见范围：public / whitelist / admin_only
	AllowedWorkspaces string // 白名单工作空间 ID 列表（JSON 数组）
	IsDefault         string // 是否为该引擎的平台默认数据池
	Note              string // 数据池备注说明
	CreatedAt         string // 创建时间
	UpdatedAt         string // 更新时间
	DeletedAt         string // 软删除时间
}

// dataPoolsColumns holds the columns for the table data_pools.
var dataPoolsColumns = DataPoolsColumns{
	Id:                "id",
	Slug:              "slug",
	Name:              "name",
	EngineType:        "engine_type",
	Visibility:        "visibility",
	AllowedWorkspaces: "allowed_workspaces",
	IsDefault:         "is_default",
	Note:              "note",
	CreatedAt:         "created_at",
	UpdatedAt:         "updated_at",
	DeletedAt:         "deleted_at",
}

// NewDataPoolsDao creates and returns a new DAO object for table data access.
func NewDataPoolsDao(handlers ...gdb.ModelHandler) *DataPoolsDao {
	return &DataPoolsDao{
		group:    "default",
		table:    "data_pools",
		columns:  dataPoolsColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *DataPoolsDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *DataPoolsDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *DataPoolsDao) Columns() DataPoolsColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *DataPoolsDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *DataPoolsDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *DataPoolsDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
