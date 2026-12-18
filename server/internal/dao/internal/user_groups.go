// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// UserGroupsDao is the data access object for the table user_groups.
type UserGroupsDao struct {
	table    string             // table is the underlying table name of the DAO.
	group    string             // group is the database configuration group name of the current DAO.
	columns  UserGroupsColumns  // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler // handlers for customized model modification.
}

// UserGroupsColumns defines and stores column names for the table user_groups.
type UserGroupsColumns struct {
	Id             string // 用户组主键 ID
	Slug           string // 用户组唯一短名（小写字母数字连字符）
	Name           string // 用户组显示名称
	Description    string // 用户组用途说明
	QuotaJson      string // 组配额模板 JSON（最大应用数、副本上限、CPU/内存、是否允许镜像与 PG）
	AllowedPoolIds string // 授权该用户组可调度的节点池 ID 数组
	CreatedAt      string // 创建时间
	UpdatedAt      string // 更新时间
	DeletedAt      string // 软删除时间
}

// userGroupsColumns holds the columns for the table user_groups.
var userGroupsColumns = UserGroupsColumns{
	Id:             "id",
	Slug:           "slug",
	Name:           "name",
	Description:    "description",
	QuotaJson:      "quota_json",
	AllowedPoolIds: "allowed_pool_ids",
	CreatedAt:      "created_at",
	UpdatedAt:      "updated_at",
	DeletedAt:      "deleted_at",
}

// NewUserGroupsDao creates and returns a new DAO object for table data access.
func NewUserGroupsDao(handlers ...gdb.ModelHandler) *UserGroupsDao {
	return &UserGroupsDao{
		group:    "default",
		table:    "user_groups",
		columns:  userGroupsColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *UserGroupsDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *UserGroupsDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *UserGroupsDao) Columns() UserGroupsColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *UserGroupsDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *UserGroupsDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *UserGroupsDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
