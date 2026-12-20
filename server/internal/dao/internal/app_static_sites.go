// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// AppStaticSitesDao is the data access object for the table app_static_sites.
type AppStaticSitesDao struct {
	table    string                // table is the underlying table name of the DAO.
	group    string                // group is the database configuration group name of the current DAO.
	columns  AppStaticSitesColumns // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler    // handlers for customized model modification.
}

// AppStaticSitesColumns defines and stores column names for the table app_static_sites.
type AppStaticSitesColumns struct {
	Id            string // 静态版本主键 ID
	AppId         string // 归属应用 ID
	VersionNo     string // 应用内递增静态版本号（1, 2, 3...）
	StoragePrefix string // 底层静态文件集合存储前缀（如 static/app_1/v1）
	FileCount     string // 本版本包含的静态文件总数
	TotalBytes    string // 本版本静态资源总字节数
	SpaFallback   string // 未命中路径时是否自动回退至 index.html（适配单页应用路由）
	ManifestJson  string // 文件路径到元信息（size/content_type/storage_key）的索引映射 JSON
	IsActive      string // 是否为当前生效对外服务的静态版本
	Note          string // 本次静态发布备注
	CreatedBy     string // 发布操作人用户 ID
	CreatedAt     string // 创建时间
	UpdatedAt     string // 更新时间
}

// appStaticSitesColumns holds the columns for the table app_static_sites.
var appStaticSitesColumns = AppStaticSitesColumns{
	Id:            "id",
	AppId:         "app_id",
	VersionNo:     "version_no",
	StoragePrefix: "storage_prefix",
	FileCount:     "file_count",
	TotalBytes:    "total_bytes",
	SpaFallback:   "spa_fallback",
	ManifestJson:  "manifest_json",
	IsActive:      "is_active",
	Note:          "note",
	CreatedBy:     "created_by",
	CreatedAt:     "created_at",
	UpdatedAt:     "updated_at",
}

// NewAppStaticSitesDao creates and returns a new DAO object for table data access.
func NewAppStaticSitesDao(handlers ...gdb.ModelHandler) *AppStaticSitesDao {
	return &AppStaticSitesDao{
		group:    "default",
		table:    "app_static_sites",
		columns:  appStaticSitesColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *AppStaticSitesDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *AppStaticSitesDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *AppStaticSitesDao) Columns() AppStaticSitesColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *AppStaticSitesDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *AppStaticSitesDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *AppStaticSitesDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
