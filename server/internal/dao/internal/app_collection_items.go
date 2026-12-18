// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// AppCollectionItemsDao is the data access object for the table app_collection_items.
type AppCollectionItemsDao struct {
	table    string                    // table is the underlying table name of the DAO.
	group    string                    // group is the database configuration group name of the current DAO.
	columns  AppCollectionItemsColumns // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler        // handlers for customized model modification.
}

// AppCollectionItemsColumns defines and stores column names for the table app_collection_items.
type AppCollectionItemsColumns struct {
	Id             string // 文档主键 ID
	AppId          string // 所属应用 ID（强隔离命名空间）
	CollectionName string // 集合/表名称
	Doc            string // 文档 JSONB 数据内容
	CreatedAt      string // 创建时间
	UpdatedAt      string // 更新时间
}

// appCollectionItemsColumns holds the columns for the table app_collection_items.
var appCollectionItemsColumns = AppCollectionItemsColumns{
	Id:             "id",
	AppId:          "app_id",
	CollectionName: "collection_name",
	Doc:            "doc",
	CreatedAt:      "created_at",
	UpdatedAt:      "updated_at",
}

// NewAppCollectionItemsDao creates and returns a new DAO object for table data access.
func NewAppCollectionItemsDao(handlers ...gdb.ModelHandler) *AppCollectionItemsDao {
	return &AppCollectionItemsDao{
		group:    "default",
		table:    "app_collection_items",
		columns:  appCollectionItemsColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *AppCollectionItemsDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *AppCollectionItemsDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *AppCollectionItemsDao) Columns() AppCollectionItemsColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *AppCollectionItemsDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *AppCollectionItemsDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *AppCollectionItemsDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
