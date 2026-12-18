// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// WorkspaceMembersDao is the data access object for the table workspace_members.
type WorkspaceMembersDao struct {
	table    string                  // table is the underlying table name of the DAO.
	group    string                  // group is the database configuration group name of the current DAO.
	columns  WorkspaceMembersColumns // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler      // handlers for customized model modification.
}

// WorkspaceMembersColumns defines and stores column names for the table workspace_members.
type WorkspaceMembersColumns struct {
	Id          string // 成员关系主键 ID
	WorkspaceId string // 所属工作空间 ID
	UserId      string // 成员用户 ID
	Role        string // 空间角色：workspace_owner / developer / viewer
	CreatedAt   string // 创建时间
	UpdatedAt   string // 更新时间
	DeletedAt   string // 软删除时间
}

// workspaceMembersColumns holds the columns for the table workspace_members.
var workspaceMembersColumns = WorkspaceMembersColumns{
	Id:          "id",
	WorkspaceId: "workspace_id",
	UserId:      "user_id",
	Role:        "role",
	CreatedAt:   "created_at",
	UpdatedAt:   "updated_at",
	DeletedAt:   "deleted_at",
}

// NewWorkspaceMembersDao creates and returns a new DAO object for table data access.
func NewWorkspaceMembersDao(handlers ...gdb.ModelHandler) *WorkspaceMembersDao {
	return &WorkspaceMembersDao{
		group:    "default",
		table:    "workspace_members",
		columns:  workspaceMembersColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *WorkspaceMembersDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *WorkspaceMembersDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *WorkspaceMembersDao) Columns() WorkspaceMembersColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *WorkspaceMembersDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *WorkspaceMembersDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *WorkspaceMembersDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
