// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// BillingDailyLimits is the golang structure for table billing_daily_limits.
type BillingDailyLimits struct {
	Id                           int64       `json:"id"                               orm:"id"                               description:"上限配置主键 ID"`                        // 上限配置主键 ID
	UserId                       int64       `json:"user_id"                          orm:"user_id"                          description:"所属个人用户 ID"`                        // 所属个人用户 ID
	AppId                        int64       `json:"app_id"                           orm:"app_id"                           description:"目标应用 ID（0 表示个人账号级全局上限）"`           // 目标应用 ID（0 表示个人账号级全局上限）
	MaxDailyGbs                  float64     `json:"max_daily_gbs"                    orm:"max_daily_gbs"                    description:"云函数每日最大资源使用量（GBs，0 表示不限）"`         // 云函数每日最大资源使用量（GBs，0 表示不限）
	MaxDailyInvocations          int64       `json:"max_daily_invocations"            orm:"max_daily_invocations"            description:"云函数每日最大调用次数（0 表示不限）"`              // 云函数每日最大调用次数（0 表示不限）
	MaxDailyEgressMb             int64       `json:"max_daily_egress_mb"              orm:"max_daily_egress_mb"              description:"云函数每日最大出网流量（MB，0 表示不限）"`           // 云函数每日最大出网流量（MB，0 表示不限）
	MaxDailyRu                   int64       `json:"max_daily_ru"                     orm:"max_daily_ru"                     description:"内置数据层每日最大读操作量（RU，0 表示不限）"`         // 内置数据层每日最大读操作量（RU，0 表示不限）
	MaxDailyWu                   int64       `json:"max_daily_wu"                     orm:"max_daily_wu"                     description:"内置数据层每日最大写操作量（WU，0 表示不限）"`         // 内置数据层每日最大写操作量（WU，0 表示不限）
	MaxStorageMb                 int64       `json:"max_storage_mb"                   orm:"max_storage_mb"                   description:"内置数据层最大累计存储容量（MB，0 表示不限）"`         // 内置数据层最大累计存储容量（MB，0 表示不限）
	Enabled                      bool        `json:"enabled"                          orm:"enabled"                          description:"是否启用该上限拦截规则"`                      // 是否启用该上限拦截规则
	CreatedAt                    *gtime.Time `json:"created_at"                       orm:"created_at"                       description:"创建时间"`                             // 创建时间
	UpdatedAt                    *gtime.Time `json:"updated_at"                       orm:"updated_at"                       description:"更新时间"`                             // 更新时间
	MaxMonthlyGbs                float64     `json:"max_monthly_gbs"                  orm:"max_monthly_gbs"                  description:"云函数每月最大资源使用量（GBs/月，0 表示不限）"`       // 云函数每月最大资源使用量（GBs/月，0 表示不限）
	MaxMonthlyInvocations        int64       `json:"max_monthly_invocations"          orm:"max_monthly_invocations"          description:"云函数每月最大调用次数（次/月，0 表示不限）"`          // 云函数每月最大调用次数（次/月，0 表示不限）
	MaxMonthlyFnEgressMb         int64       `json:"max_monthly_fn_egress_mb"         orm:"max_monthly_fn_egress_mb"         description:"云函数每月最大出网流量（MB/月，0 表示不限）"`         // 云函数每月最大出网流量（MB/月，0 表示不限）
	MaxDbStorageMb               int64       `json:"max_db_storage_mb"                orm:"max_db_storage_mb"                description:"云数据库最大容量（MB，0 表示不限）"`              // 云数据库最大容量（MB，0 表示不限）
	MaxDbCollections             int         `json:"max_db_collections"               orm:"max_db_collections"               description:"云数据库最大集合或数据表数量（个，0 表示不限）"`         // 云数据库最大集合或数据表数量（个，0 表示不限）
	MaxDbIndexes                 int         `json:"max_db_indexes"                   orm:"max_db_indexes"                   description:"云数据库最大索引数量（个，0 表示不限）"`             // 云数据库最大索引数量（个，0 表示不限）
	MaxCloudStorageMb            int64       `json:"max_cloud_storage_mb"             orm:"max_cloud_storage_mb"             description:"内置云存储最大容量（MB，0 表示不限）"`             // 内置云存储最大容量（MB，0 表示不限）
	MaxMonthlyStorageDownloadOps int64       `json:"max_monthly_storage_download_ops" orm:"max_monthly_storage_download_ops" description:"内置云存储每月最大下载操作次数（次/月，0 表示不限）"`      // 内置云存储每月最大下载操作次数（次/月，0 表示不限）
	MaxMonthlyStorageUploadOps   int64       `json:"max_monthly_storage_upload_ops"   orm:"max_monthly_storage_upload_ops"   description:"内置云存储每月最大上传操作次数（次/月，0 表示不限）"`      // 内置云存储每月最大上传操作次数（次/月，0 表示不限）
	MaxMonthlyStorageEgressMb    int64       `json:"max_monthly_storage_egress_mb"    orm:"max_monthly_storage_egress_mb"    description:"内置云存储每月最大出网流量（MB/月，0 表示不限）"`       // 内置云存储每月最大出网流量（MB/月，0 表示不限）
	MaxStaticStorageMb           int64       `json:"max_static_storage_mb"            orm:"max_static_storage_mb"            description:"前端网页托管最大容量（MB，0 表示不限）"`            // 前端网页托管最大容量（MB，0 表示不限）
	MaxMonthlyStaticEgressMb     int64       `json:"max_monthly_static_egress_mb"     orm:"max_monthly_static_egress_mb"     description:"前端网页托管每月最大出网流量（MB/月，0 表示不限）"`      // 前端网页托管每月最大出网流量（MB/月，0 表示不限）
	MaxDailyVcpuSec              float64     `json:"max_daily_vcpu_sec"               orm:"max_daily_vcpu_sec"               description:"云函数每日最大 CPU 使用量（vCPU·秒，0 表示不限）"`   // 云函数每日最大 CPU 使用量（vCPU·秒，0 表示不限）
	MaxMonthlyVcpuSec            float64     `json:"max_monthly_vcpu_sec"             orm:"max_monthly_vcpu_sec"             description:"云函数每月最大 CPU 使用量（vCPU·秒/月，0 表示不限）"` // 云函数每月最大 CPU 使用量（vCPU·秒/月，0 表示不限）
}
