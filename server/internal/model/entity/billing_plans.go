// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// BillingPlans is the golang structure for table billing_plans.
type BillingPlans struct {
	Id                             int64       `json:"id"                                 orm:"id"                                 description:"套餐模板主键 ID"`                                                      // 套餐模板主键 ID
	Code                           string      `json:"code"                               orm:"code"                               description:"套餐唯一编码（free/basic/standard/pro/enterprise/flagship）"`            // 套餐唯一编码（free/basic/standard/pro/enterprise/flagship）
	Name                           string      `json:"name"                               orm:"name"                               description:"套餐中文名称"`                                                         // 套餐中文名称
	Description                    string      `json:"description"                        orm:"description"                        description:"套餐定位与适用说明"`                                                      // 套餐定位与适用说明
	PriceMonthMicro                int64       `json:"price_month_micro"                  orm:"price_month_micro"                  description:"包月售价（微元/月，1元=1,000,000微元，0 表示免费）"`                               // 包月售价（微元/月，1元=1,000,000微元，0 表示免费）
	SortOrder                      int         `json:"sort_order"                         orm:"sort_order"                         description:"前端展示排序权重（升序）"`                                                   // 前端展示排序权重（升序）
	IsPublic                       bool        `json:"is_public"                          orm:"is_public"                          description:"是否向普通用户公开展示并允许自助开通"`                                             // 是否向普通用户公开展示并允许自助开通
	IsEnabled                      bool        `json:"is_enabled"                         orm:"is_enabled"                         description:"是否启用（关闭后不可新购或升配至此档）"`                                            // 是否启用（关闭后不可新购或升配至此档）
	QuotaMonthlyGbs                float64     `json:"quota_monthly_gbs"                  orm:"quota_monthly_gbs"                  description:"套餐包含云函数月度资源使用量（GBs/月）"`                                          // 套餐包含云函数月度资源使用量（GBs/月）
	QuotaMonthlyInvocations        int64       `json:"quota_monthly_invocations"          orm:"quota_monthly_invocations"          description:"套餐包含云函数月度调用次数（次/月）"`                                             // 套餐包含云函数月度调用次数（次/月）
	QuotaMonthlyFnEgressMb         int64       `json:"quota_monthly_fn_egress_mb"         orm:"quota_monthly_fn_egress_mb"         description:"套餐包含云函数月度出网流量（MB/月）"`                                            // 套餐包含云函数月度出网流量（MB/月）
	QuotaDbStorageMb               int64       `json:"quota_db_storage_mb"                orm:"quota_db_storage_mb"                description:"套餐包含云数据库容量（MB）"`                                                 // 套餐包含云数据库容量（MB）
	QuotaDailyRu                   int64       `json:"quota_daily_ru"                     orm:"quota_daily_ru"                     description:"套餐包含云数据库每日读操作量（RU/天）"`                                           // 套餐包含云数据库每日读操作量（RU/天）
	QuotaDailyWu                   int64       `json:"quota_daily_wu"                     orm:"quota_daily_wu"                     description:"套餐包含云数据库每日写操作量（WU/天）"`                                           // 套餐包含云数据库每日写操作量（WU/天）
	QuotaDbCollections             int         `json:"quota_db_collections"               orm:"quota_db_collections"               description:"套餐包含云数据库集合或数据表数量上限（个）"`                                          // 套餐包含云数据库集合或数据表数量上限（个）
	QuotaDbIndexes                 int         `json:"quota_db_indexes"                   orm:"quota_db_indexes"                   description:"套餐包含云数据库索引数量上限（个）"`                                              // 套餐包含云数据库索引数量上限（个）
	QuotaCloudStorageMb            int64       `json:"quota_cloud_storage_mb"             orm:"quota_cloud_storage_mb"             description:"套餐包含内置云存储容量（MB）"`                                                // 套餐包含内置云存储容量（MB）
	QuotaMonthlyStorageDownloadOps int64       `json:"quota_monthly_storage_download_ops" orm:"quota_monthly_storage_download_ops" description:"套餐包含内置云存储月度下载操作次数（次/月）"`                                         // 套餐包含内置云存储月度下载操作次数（次/月）
	QuotaMonthlyStorageUploadOps   int64       `json:"quota_monthly_storage_upload_ops"   orm:"quota_monthly_storage_upload_ops"   description:"套餐包含内置云存储月度上传操作次数（次/月）"`                                         // 套餐包含内置云存储月度上传操作次数（次/月）
	QuotaMonthlyStorageEgressMb    int64       `json:"quota_monthly_storage_egress_mb"    orm:"quota_monthly_storage_egress_mb"    description:"套餐包含内置云存储月度出网流量（MB/月）"`                                          // 套餐包含内置云存储月度出网流量（MB/月）
	QuotaStaticStorageMb           int64       `json:"quota_static_storage_mb"            orm:"quota_static_storage_mb"            description:"套餐包含前端网页托管容量（MB）"`                                               // 套餐包含前端网页托管容量（MB）
	QuotaMonthlyStaticEgressMb     int64       `json:"quota_monthly_static_egress_mb"     orm:"quota_monthly_static_egress_mb"     description:"套餐包含前端网页托管月度出网流量（MB/月）"`                                         // 套餐包含前端网页托管月度出网流量（MB/月）
	CreatedAt                      *gtime.Time `json:"created_at"                         orm:"created_at"                         description:"创建时间"`                                                           // 创建时间
	UpdatedAt                      *gtime.Time `json:"updated_at"                         orm:"updated_at"                         description:"更新时间"`                                                           // 更新时间
	DeletedAt                      *gtime.Time `json:"deleted_at"                         orm:"deleted_at"                         description:"软删除时间"`                                                          // 软删除时间
	QuotaMonthlyVcpuSec            float64     `json:"quota_monthly_vcpu_sec"             orm:"quota_monthly_vcpu_sec"             description:"套餐包含云函数月度 CPU 使用量（vCPU·秒/月）"`                                    // 套餐包含云函数月度 CPU 使用量（vCPU·秒/月）
	AllowPgDirect                  bool        `json:"allow_pg_direct"                    orm:"allow_pg_direct"                    description:"是否允许容器通过 DATABASE_URL 直连独立 PostgreSQL Schema（免费版默认关闭，付费套餐默认开启）"` // 是否允许容器通过 DATABASE_URL 直连独立 PostgreSQL Schema（免费版默认关闭，付费套餐默认开启）
}
