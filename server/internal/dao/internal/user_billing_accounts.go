// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// UserBillingAccountsDao is the data access object for the table user_billing_accounts.
type UserBillingAccountsDao struct {
	table    string                     // table is the underlying table name of the DAO.
	group    string                     // group is the database configuration group name of the current DAO.
	columns  UserBillingAccountsColumns // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler         // handlers for customized model modification.
}

// UserBillingAccountsColumns defines and stores column names for the table user_billing_accounts.
type UserBillingAccountsColumns struct {
	Id                 string // 计费账户主键 ID
	UserId             string // 关联个人用户 ID（全局唯一）
	BalanceMicro       string // 正式可用余额（微元，可为负数表示欠费）
	FreeCreditMicro    string // 赠送体验金或免费抵扣额度（微元，结算时优先扣减）
	CreditLimitMicro   string // 允许透支信用额度（微元）
	TotalConsumedMicro string // 历史累计已出账消费总额（微元）
	Status             string // 账户状态：active（正常）/ overdue（欠费停服）/ frozen（人工冻结）
	OverdueSince       string // 首次进入欠费状态的时间
	CreatedAt          string // 创建时间
	UpdatedAt          string // 更新时间
}

// userBillingAccountsColumns holds the columns for the table user_billing_accounts.
var userBillingAccountsColumns = UserBillingAccountsColumns{
	Id:                 "id",
	UserId:             "user_id",
	BalanceMicro:       "balance_micro",
	FreeCreditMicro:    "free_credit_micro",
	CreditLimitMicro:   "credit_limit_micro",
	TotalConsumedMicro: "total_consumed_micro",
	Status:             "status",
	OverdueSince:       "overdue_since",
	CreatedAt:          "created_at",
	UpdatedAt:          "updated_at",
}

// NewUserBillingAccountsDao creates and returns a new DAO object for table data access.
func NewUserBillingAccountsDao(handlers ...gdb.ModelHandler) *UserBillingAccountsDao {
	return &UserBillingAccountsDao{
		group:    "default",
		table:    "user_billing_accounts",
		columns:  userBillingAccountsColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *UserBillingAccountsDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *UserBillingAccountsDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *UserBillingAccountsDao) Columns() UserBillingAccountsColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *UserBillingAccountsDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *UserBillingAccountsDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *UserBillingAccountsDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
