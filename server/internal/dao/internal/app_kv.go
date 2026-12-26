// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// AppKvDao is the data access object for the table app_kv.
type AppKvDao struct {
	table    string             // table is the underlying table name of the DAO.
	group    string             // group is the database configuration group name of the current DAO.
	columns  AppKvColumns       // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler // handlers for customized model modification.
}

// AppKvColumns defines and stores column names for the table app_kv.
type AppKvColumns struct {
	AppId     string // 所属应用 ID（强隔离命名空间）
	KvKey     string // 键名（支持按前缀查询）
	KvValue   string // JSONB 格式键值内容
	ExpiresAt string // 过期时间（NULL 表示永不过期）
	CreatedAt string // 创建时间
	UpdatedAt string // 更新时间
	Version   string // 记录版本号（每次写入/局部合并/原子增减自动递增，用于乐观锁 CAS 与安全解锁）
}

// appKvColumns holds the columns for the table app_kv.
var appKvColumns = AppKvColumns{
	AppId:     "app_id",
	KvKey:     "kv_key",
	KvValue:   "kv_value",
	ExpiresAt: "expires_at",
	CreatedAt: "created_at",
	UpdatedAt: "updated_at",
	Version:   "version",
}

// NewAppKvDao creates and returns a new DAO object for table data access.
func NewAppKvDao(handlers ...gdb.ModelHandler) *AppKvDao {
	return &AppKvDao{
		group:    "default",
		table:    "app_kv",
		columns:  appKvColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *AppKvDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *AppKvDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *AppKvDao) Columns() AppKvColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *AppKvDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *AppKvDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *AppKvDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
