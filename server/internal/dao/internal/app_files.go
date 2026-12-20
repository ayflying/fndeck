// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// AppFilesDao is the data access object for the table app_files.
type AppFilesDao struct {
	table    string             // table is the underlying table name of the DAO.
	group    string             // group is the database configuration group name of the current DAO.
	columns  AppFilesColumns    // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler // handlers for customized model modification.
}

// AppFilesColumns defines and stores column names for the table app_files.
type AppFilesColumns struct {
	Id          string // 文件记录主键 ID
	AppId       string // 归属应用 ID（强隔离命名空间）
	FilePath    string // 应用内规范化相对路径（如 images/avatar.png，不含前导斜杠）
	StorageKey  string // 底层对象存储或本地卷实际相对键名
	ContentType string // 文件 MIME 内容类型
	SizeBytes   string // 文件字节大小
	Sha256      string // 文件内容 SHA-256 校验值
	IsPublic    string // 是否允许免鉴权公开直链访问
	CreatedAt   string // 创建时间
	UpdatedAt   string // 更新时间
	DeletedAt   string // 软删除时间
}

// appFilesColumns holds the columns for the table app_files.
var appFilesColumns = AppFilesColumns{
	Id:          "id",
	AppId:       "app_id",
	FilePath:    "file_path",
	StorageKey:  "storage_key",
	ContentType: "content_type",
	SizeBytes:   "size_bytes",
	Sha256:      "sha256",
	IsPublic:    "is_public",
	CreatedAt:   "created_at",
	UpdatedAt:   "updated_at",
	DeletedAt:   "deleted_at",
}

// NewAppFilesDao creates and returns a new DAO object for table data access.
func NewAppFilesDao(handlers ...gdb.ModelHandler) *AppFilesDao {
	return &AppFilesDao{
		group:    "default",
		table:    "app_files",
		columns:  appFilesColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *AppFilesDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *AppFilesDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *AppFilesDao) Columns() AppFilesColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *AppFilesDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *AppFilesDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *AppFilesDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
