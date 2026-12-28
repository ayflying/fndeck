// ==========================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// ==========================================================================

package internal

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/frame/g"
)

// BillingPlansDao is the data access object for the table billing_plans.
type BillingPlansDao struct {
	table    string              // table is the underlying table name of the DAO.
	group    string              // group is the database configuration group name of the current DAO.
	columns  BillingPlansColumns // columns contains all the column names of Table for convenient usage.
	handlers []gdb.ModelHandler  // handlers for customized model modification.
}

// BillingPlansColumns defines and stores column names for the table billing_plans.
type BillingPlansColumns struct {
	Id                             string // 套餐模板主键 ID
	Code                           string // 套餐唯一编码（free/basic/standard/pro/enterprise/flagship）
	Name                           string // 套餐中文名称
	Description                    string // 套餐定位与适用说明
	PriceMonthMicro                string // 包月售价（微元/月，1元=1,000,000微元，0 表示免费）
	SortOrder                      string // 前端展示排序权重（升序）
	IsPublic                       string // 是否向普通用户公开展示并允许自助开通
	IsEnabled                      string // 是否启用（关闭后不可新购或升配至此档）
	QuotaMonthlyGbs                string // 套餐包含云函数月度资源使用量（GBs/月）
	QuotaMonthlyInvocations        string // 套餐包含云函数月度调用次数（次/月）
	QuotaMonthlyFnEgressMb         string // 套餐包含云函数月度出网流量（MB/月）
	QuotaDbStorageMb               string // 套餐包含云数据库容量（MB）
	QuotaDailyRu                   string // 套餐包含云数据库每日读操作量（RU/天）
	QuotaDailyWu                   string // 套餐包含云数据库每日写操作量（WU/天）
	QuotaDbCollections             string // 套餐包含云数据库集合或数据表数量上限（个）
	QuotaDbIndexes                 string // 套餐包含云数据库索引数量上限（个）
	QuotaCloudStorageMb            string // 套餐包含内置云存储容量（MB）
	QuotaMonthlyStorageDownloadOps string // 套餐包含内置云存储月度下载操作次数（次/月）
	QuotaMonthlyStorageUploadOps   string // 套餐包含内置云存储月度上传操作次数（次/月）
	QuotaMonthlyStorageEgressMb    string // 套餐包含内置云存储月度出网流量（MB/月）
	QuotaStaticStorageMb           string // 套餐包含前端网页托管容量（MB）
	QuotaMonthlyStaticEgressMb     string // 套餐包含前端网页托管月度出网流量（MB/月）
	CreatedAt                      string // 创建时间
	UpdatedAt                      string // 更新时间
	DeletedAt                      string // 软删除时间
	QuotaMonthlyVcpuSec            string // 套餐包含云函数月度 CPU 使用量（vCPU·秒/月）
	AllowPgDirect                  string // 是否允许容器通过 DATABASE_URL 直连独立 PostgreSQL Schema（免费版默认关闭，付费套餐默认开启）
}

// billingPlansColumns holds the columns for the table billing_plans.
var billingPlansColumns = BillingPlansColumns{
	Id:                             "id",
	Code:                           "code",
	Name:                           "name",
	Description:                    "description",
	PriceMonthMicro:                "price_month_micro",
	SortOrder:                      "sort_order",
	IsPublic:                       "is_public",
	IsEnabled:                      "is_enabled",
	QuotaMonthlyGbs:                "quota_monthly_gbs",
	QuotaMonthlyInvocations:        "quota_monthly_invocations",
	QuotaMonthlyFnEgressMb:         "quota_monthly_fn_egress_mb",
	QuotaDbStorageMb:               "quota_db_storage_mb",
	QuotaDailyRu:                   "quota_daily_ru",
	QuotaDailyWu:                   "quota_daily_wu",
	QuotaDbCollections:             "quota_db_collections",
	QuotaDbIndexes:                 "quota_db_indexes",
	QuotaCloudStorageMb:            "quota_cloud_storage_mb",
	QuotaMonthlyStorageDownloadOps: "quota_monthly_storage_download_ops",
	QuotaMonthlyStorageUploadOps:   "quota_monthly_storage_upload_ops",
	QuotaMonthlyStorageEgressMb:    "quota_monthly_storage_egress_mb",
	QuotaStaticStorageMb:           "quota_static_storage_mb",
	QuotaMonthlyStaticEgressMb:     "quota_monthly_static_egress_mb",
	CreatedAt:                      "created_at",
	UpdatedAt:                      "updated_at",
	DeletedAt:                      "deleted_at",
	QuotaMonthlyVcpuSec:            "quota_monthly_vcpu_sec",
	AllowPgDirect:                  "allow_pg_direct",
}

// NewBillingPlansDao creates and returns a new DAO object for table data access.
func NewBillingPlansDao(handlers ...gdb.ModelHandler) *BillingPlansDao {
	return &BillingPlansDao{
		group:    "default",
		table:    "billing_plans",
		columns:  billingPlansColumns,
		handlers: handlers,
	}
}

// DB retrieves and returns the underlying raw database management object of the current DAO.
func (dao *BillingPlansDao) DB() gdb.DB {
	return g.DB(dao.group)
}

// Table returns the table name of the current DAO.
func (dao *BillingPlansDao) Table() string {
	return dao.table
}

// Columns returns all column names of the current DAO.
func (dao *BillingPlansDao) Columns() BillingPlansColumns {
	return dao.columns
}

// Group returns the database configuration group name of the current DAO.
func (dao *BillingPlansDao) Group() string {
	return dao.group
}

// Ctx creates and returns a Model for the current DAO. It automatically sets the context for the current operation.
func (dao *BillingPlansDao) Ctx(ctx context.Context) *gdb.Model {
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
func (dao *BillingPlansDao) Transaction(ctx context.Context, f func(ctx context.Context, tx gdb.TX) error) (err error) {
	return dao.Ctx(ctx).Transaction(ctx, f)
}
