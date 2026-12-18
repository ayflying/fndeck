// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// UserGroupMembersDao is the data access object for the table user_group_members.
type UserGroupMembersDao struct {
	table    string                  // table is the underlying table name of the DAO.
	group    string                  // group is the database configuration group name of the current DAO.
	columns  UserGroupMembersColumns // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler      // handlers for customized model modification.
}

// UserGroupMembersColumns defines and stores column names for the table user_group_members.
type UserGroupMembersColumns struct {
	Id        string // 关联记录主键 ID
	GroupId   string // 所属用户组 ID
	UserId    string // 成员用户 ID
	CreatedAt string // 加入时间
	UpdatedAt string // 更新时间
}

// userGroupMembersColumns holds the columns for the table user_group_members.
var userGroupMembersColumns = UserGroupMembersColumns{
	Id:        "id",
	GroupId:   "group_id",
	UserId:    "user_id",
	CreatedAt: "created_at",
	UpdatedAt: "updated_at",
}

// NewUserGroupMembersDao creates and returns a new DAO object for table data access.
func NewUserGroupMembersDao(handlers ...gdb.ModelHandler) *UserGroupMembersDao {
	return &UserGroupMembersDao{
		group:    "default",
		table:    "user_group_members",
		columns:  userGroupMembersColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *UserGroupMembersDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *UserGroupMembersDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *UserGroupMembersDao) Columns() UserGroupMembersColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *UserGroupMembersDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *UserGroupMembersDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *UserGroupMembersDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
