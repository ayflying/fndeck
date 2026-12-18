// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// AppDomainsDao is the data access object for the table app_domains.
type AppDomainsDao struct {
	table    string             // table is the underlying table name of the DAO.
	group    string             // group is the database configuration group name of the current DAO.
	columns  AppDomainsColumns  // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler // handlers for customized model modification.
}

// AppDomainsColumns defines and stores column names for the table app_domains.
type AppDomainsColumns struct {
	Id          string // 域名绑定主键 ID
	AppId       string // 归属应用 ID
	Domain      string // 规范化小写完整域名（如 api.example.com），全局未删除唯一
	Enabled     string // 是否启用该自定义域名路由
	VerifyToken string // 可选 DNS TXT 校验令牌
	VerifiedAt  string // 最近一次域名连通或归属校验通过时间
	Note        string // 备注说明
	CreatedAt   string // 创建时间
	UpdatedAt   string // 更新时间
	DeletedAt   string // 软删除时间
}

// appDomainsColumns holds the columns for the table app_domains.
var appDomainsColumns = AppDomainsColumns{
	Id:          "id",
	AppId:       "app_id",
	Domain:      "domain",
	Enabled:     "enabled",
	VerifyToken: "verify_token",
	VerifiedAt:  "verified_at",
	Note:        "note",
	CreatedAt:   "created_at",
	UpdatedAt:   "updated_at",
	DeletedAt:   "deleted_at",
}

// NewAppDomainsDao creates and returns a new DAO object for table data access.
func NewAppDomainsDao(handlers ...gdb.ModelHandler) *AppDomainsDao {
	return &AppDomainsDao{
		group:    "default",
		table:    "app_domains",
		columns:  appDomainsColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *AppDomainsDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *AppDomainsDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *AppDomainsDao) Columns() AppDomainsColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *AppDomainsDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *AppDomainsDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *AppDomainsDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
