// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// BillingLedgerDao is the data access object for the table billing_ledger.
type BillingLedgerDao struct {
	table    string               // table is the underlying table name of the DAO.
	group    string               // group is the database configuration group name of the current DAO.
	columns  BillingLedgerColumns // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler   // handlers for customized model modification.
}

// BillingLedgerColumns defines and stores column names for the table billing_ledger.
type BillingLedgerColumns struct {
	Id                   string // 流水主键 ID
	UserId               string // 个人用户 ID
	EntryType            string // 流水类型：usage_charge / admin_adjust / grant_credit / credit_limit / recharge / plan_purchase / plan_refund
	AmountMicro          string // 正式余额变动金额（微元，正数入账、负数扣费）
	FreeCreditDeltaMicro string // 赠送体验金变动金额（微元，正数发放、负数抵扣）
	BalanceAfterMicro    string // 变动后正式余额快照（微元）
	FreeCreditAfterMicro string // 变动后体验金快照（微元）
	RefKey               string // 幂等业务关联键（如 hourly:2026122015:u12、adjust:<uuid>）
	OperatorUserId       string // 操作人用户 ID（系统自动结算为 0）
	Remark               string // 中文摘要说明
	CreatedAt            string // 入账时间
}

// billingLedgerColumns holds the columns for the table billing_ledger.
var billingLedgerColumns = BillingLedgerColumns{
	Id:                   "id",
	UserId:               "user_id",
	EntryType:            "entry_type",
	AmountMicro:          "amount_micro",
	FreeCreditDeltaMicro: "free_credit_delta_micro",
	BalanceAfterMicro:    "balance_after_micro",
	FreeCreditAfterMicro: "free_credit_after_micro",
	RefKey:               "ref_key",
	OperatorUserId:       "operator_user_id",
	Remark:               "remark",
	CreatedAt:            "created_at",
}

// NewBillingLedgerDao creates and returns a new DAO object for table data access.
func NewBillingLedgerDao(handlers ...gdb.ModelHandler) *BillingLedgerDao {
	return &BillingLedgerDao{
		group:    "default",
		table:    "billing_ledger",
		columns:  billingLedgerColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *BillingLedgerDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *BillingLedgerDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *BillingLedgerDao) Columns() BillingLedgerColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *BillingLedgerDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *BillingLedgerDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *BillingLedgerDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
