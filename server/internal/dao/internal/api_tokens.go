// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// ApiTokensDao is the data access object for the table api_tokens.
type ApiTokensDao struct {
	table    string             // table is the underlying table name of the DAO.
	group    string             // group is the database configuration group name of the current DAO.
	columns  ApiTokensColumns   // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler // handlers for customized model modification.
}

// ApiTokensColumns defines and stores column names for the table api_tokens.
type ApiTokensColumns struct {
	Id          string // 令牌主键 ID
	UserId      string // 令牌所属用户 ID
	WorkspaceId string // 限定作用的工作空间 ID（NULL 表示按用户权限跨空间）
	Name        string // 令牌备注名称
	TokenPrefix string // 令牌明文前缀（用于界面展示识别）
	TokenHash   string // 完整令牌 SHA-256 哈希值
	Scopes      string // 授权范围列表（JSONB 数组）
	LastUsedAt  string // 最近使用时间
	ExpiresAt   string // 过期时间（NULL 表示永不过期）
	RevokedAt   string // 吊销时间
	CreatedAt   string // 创建时间
	UpdatedAt   string // 更新时间
}

// apiTokensColumns holds the columns for the table api_tokens.
var apiTokensColumns = ApiTokensColumns{
	Id:          "id",
	UserId:      "user_id",
	WorkspaceId: "workspace_id",
	Name:        "name",
	TokenPrefix: "token_prefix",
	TokenHash:   "token_hash",
	Scopes:      "scopes",
	LastUsedAt:  "last_used_at",
	ExpiresAt:   "expires_at",
	RevokedAt:   "revoked_at",
	CreatedAt:   "created_at",
	UpdatedAt:   "updated_at",
}

// NewApiTokensDao creates and returns a new DAO object for table data access.
func NewApiTokensDao(handlers ...gdb.ModelHandler) *ApiTokensDao {
	return &ApiTokensDao{
		group:    "default",
		table:    "api_tokens",
		columns:  apiTokensColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *ApiTokensDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *ApiTokensDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *ApiTokensDao) Columns() ApiTokensColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *ApiTokensDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *ApiTokensDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *ApiTokensDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
