// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// BillingPlans is the golang structure of table billing_plans for DAO operations like Where/Data.
type BillingPlans struct {
	g.Meta                         `orm:"table:billing_plans, do:true"`
	Id                             any         // 套餐模板主键 ID
	Code                           any         // 套餐唯一编码（free/basic/standard/pro/enterprise/flagship）
	Name                           any         // 套餐中文名称
	Description                    any         // 套餐定位与适用说明
	PriceMonthMicro                any         // 包月售价（微元/月，1元=1,000,000微元，0 表示免费）
	SortOrder                      any         // 前端展示排序权重（升序）
	IsPublic                       any         // 是否向普通用户公开展示并允许自助开通
	IsEnabled                      any         // 是否启用（关闭后不可新购或升配至此档）
	QuotaMonthlyGbs                any         // 套餐包含云函数月度资源使用量（GBs/月）
	QuotaMonthlyInvocations        any         // 套餐包含云函数月度调用次数（次/月）
	QuotaMonthlyFnEgressMb         any         // 套餐包含云函数月度出网流量（MB/月）
	QuotaDbStorageMb               any         // 套餐包含云数据库容量（MB）
	QuotaDailyRu                   any         // 套餐包含云数据库每日读操作量（RU/天）
	QuotaDailyWu                   any         // 套餐包含云数据库每日写操作量（WU/天）
	QuotaDbCollections             any         // 套餐包含云数据库集合或数据表数量上限（个）
	QuotaDbIndexes                 any         // 套餐包含云数据库索引数量上限（个）
	QuotaCloudStorageMb            any         // 套餐包含内置云存储容量（MB）
	QuotaMonthlyStorageDownloadOps any         // 套餐包含内置云存储月度下载操作次数（次/月）
	QuotaMonthlyStorageUploadOps   any         // 套餐包含内置云存储月度上传操作次数（次/月）
	QuotaMonthlyStorageEgressMb    any         // 套餐包含内置云存储月度出网流量（MB/月）
	QuotaStaticStorageMb           any         // 套餐包含前端网页托管容量（MB）
	QuotaMonthlyStaticEgressMb     any         // 套餐包含前端网页托管月度出网流量（MB/月）
	CreatedAt                      *gtime.Time // 创建时间
	UpdatedAt                      *gtime.Time // 更新时间
	DeletedAt                      *gtime.Time // 软删除时间
	QuotaMonthlyVcpuSec            any         // 套餐包含云函数月度 CPU 使用量（vCPU·秒/月）
	AllowPgDirect                  any         // 是否允许容器通过 DATABASE_URL 直连独立 PostgreSQL Schema（免费版默认关闭，付费套餐默认开启）
}
