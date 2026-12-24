// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// BillingDailyLimitsDao is the data access object for the table billing_daily_limits.
type BillingDailyLimitsDao struct {
	table    string                    // table is the underlying table name of the DAO.
	group    string                    // group is the database configuration group name of the current DAO.
	columns  BillingDailyLimitsColumns // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler        // handlers for customized model modification.
}

// BillingDailyLimitsColumns defines and stores column names for the table billing_daily_limits.
type BillingDailyLimitsColumns struct {
	Id                           string // 上限配置主键 ID
	UserId                       string // 所属个人用户 ID
	AppId                        string // 目标应用 ID（0 表示个人账号级全局上限）
	MaxDailyGbs                  string // 云函数每日最大资源使用量（GBs，0 表示不限）
	MaxDailyInvocations          string // 云函数每日最大调用次数（0 表示不限）
	MaxDailyEgressMb             string // 云函数每日最大出网流量（MB，0 表示不限）
	MaxDailyRu                   string // 内置数据层每日最大读操作量（RU，0 表示不限）
	MaxDailyWu                   string // 内置数据层每日最大写操作量（WU，0 表示不限）
	MaxStorageMb                 string // 内置数据层最大累计存储容量（MB，0 表示不限）
	Enabled                      string // 是否启用该上限拦截规则
	CreatedAt                    string // 创建时间
	UpdatedAt                    string // 更新时间
	MaxMonthlyGbs                string // 云函数每月最大资源使用量（GBs/月，0 表示不限）
	MaxMonthlyInvocations        string // 云函数每月最大调用次数（次/月，0 表示不限）
	MaxMonthlyFnEgressMb         string // 云函数每月最大出网流量（MB/月，0 表示不限）
	MaxDbStorageMb               string // 云数据库最大容量（MB，0 表示不限）
	MaxDbCollections             string // 云数据库最大集合或数据表数量（个，0 表示不限）
	MaxDbIndexes                 string // 云数据库最大索引数量（个，0 表示不限）
	MaxCloudStorageMb            string // 内置云存储最大容量（MB，0 表示不限）
	MaxMonthlyStorageDownloadOps string // 内置云存储每月最大下载操作次数（次/月，0 表示不限）
	MaxMonthlyStorageUploadOps   string // 内置云存储每月最大上传操作次数（次/月，0 表示不限）
	MaxMonthlyStorageEgressMb    string // 内置云存储每月最大出网流量（MB/月，0 表示不限）
	MaxStaticStorageMb           string // 前端网页托管最大容量（MB，0 表示不限）
	MaxMonthlyStaticEgressMb     string // 前端网页托管每月最大出网流量（MB/月，0 表示不限）
	MaxDailyVcpuSec              string // 云函数每日最大 CPU 使用量（vCPU·秒，0 表示不限）
	MaxMonthlyVcpuSec            string // 云函数每月最大 CPU 使用量（vCPU·秒/月，0 表示不限）
}

// billingDailyLimitsColumns holds the columns for the table billing_daily_limits.
var billingDailyLimitsColumns = BillingDailyLimitsColumns{
	Id:                           "id",
	UserId:                       "user_id",
	AppId:                        "app_id",
	MaxDailyGbs:                  "max_daily_gbs",
	MaxDailyInvocations:          "max_daily_invocations",
	MaxDailyEgressMb:             "max_daily_egress_mb",
	MaxDailyRu:                   "max_daily_ru",
	MaxDailyWu:                   "max_daily_wu",
	MaxStorageMb:                 "max_storage_mb",
	Enabled:                      "enabled",
	CreatedAt:                    "created_at",
	UpdatedAt:                    "updated_at",
	MaxMonthlyGbs:                "max_monthly_gbs",
	MaxMonthlyInvocations:        "max_monthly_invocations",
	MaxMonthlyFnEgressMb:         "max_monthly_fn_egress_mb",
	MaxDbStorageMb:               "max_db_storage_mb",
	MaxDbCollections:             "max_db_collections",
	MaxDbIndexes:                 "max_db_indexes",
	MaxCloudStorageMb:            "max_cloud_storage_mb",
	MaxMonthlyStorageDownloadOps: "max_monthly_storage_download_ops",
	MaxMonthlyStorageUploadOps:   "max_monthly_storage_upload_ops",
	MaxMonthlyStorageEgressMb:    "max_monthly_storage_egress_mb",
	MaxStaticStorageMb:           "max_static_storage_mb",
	MaxMonthlyStaticEgressMb:     "max_monthly_static_egress_mb",
	MaxDailyVcpuSec:              "max_daily_vcpu_sec",
	MaxMonthlyVcpuSec:            "max_monthly_vcpu_sec",
}

// NewBillingDailyLimitsDao creates and returns a new DAO object for table data access.
func NewBillingDailyLimitsDao(handlers ...gdb.ModelHandler) *BillingDailyLimitsDao {
	return &BillingDailyLimitsDao{
		group:    "default",
		table:    "billing_daily_limits",
		columns:  billingDailyLimitsColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *BillingDailyLimitsDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *BillingDailyLimitsDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *BillingDailyLimitsDao) Columns() BillingDailyLimitsColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *BillingDailyLimitsDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *BillingDailyLimitsDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *BillingDailyLimitsDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
