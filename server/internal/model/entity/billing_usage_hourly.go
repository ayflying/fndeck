// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package entity

import (
	"github.com/gogf/gf/v2/os/gtime"
)

// BillingUsageHourly is the golang structure for table billing_usage_hourly.
type BillingUsageHourly struct {
	Id                  int64       `json:"id"                    orm:"id"                    description:"小时账单主键 ID"`                  // 小时账单主键 ID
	HourBucket          *gtime.Time `json:"hour_bucket"           orm:"hour_bucket"           description:"整点小时槽位时间"`                   // 整点小时槽位时间
	UserId              int64       `json:"user_id"               orm:"user_id"               description:"结算个人用户 ID（空间所有者）"`           // 结算个人用户 ID（空间所有者）
	WorkspaceId         int64       `json:"workspace_id"          orm:"workspace_id"          description:"所属工作空间 ID"`                  // 所属工作空间 ID
	AppId               int64       `json:"app_id"                orm:"app_id"                description:"对应应用 ID"`                    // 对应应用 ID
	PoolId              int64       `json:"pool_id"               orm:"pool_id"               description:"结算时所属节点池 ID"`                // 结算时所属节点池 ID
	PoolMultiplier      float64     `json:"pool_multiplier"       orm:"pool_multiplier"       description:"结算时节点池费率倍率快照"`               // 结算时节点池费率倍率快照
	FnInvocations       int64       `json:"fn_invocations"        orm:"fn_invocations"        description:"本小时云函数有效调用次数"`               // 本小时云函数有效调用次数
	FnGbs               float64     `json:"fn_gbs"                orm:"fn_gbs"                description:"本小时云函数活跃资源使用量（GBs）"`         // 本小时云函数活跃资源使用量（GBs）
	FnIdleGbs           float64     `json:"fn_idle_gbs"           orm:"fn_idle_gbs"           description:"本小时云函数常驻保活使用量（GBs）"`         // 本小时云函数常驻保活使用量（GBs）
	FnEgressBytes       int64       `json:"fn_egress_bytes"       orm:"fn_egress_bytes"       description:"本小时云函数网关出网流量（字节）"`           // 本小时云函数网关出网流量（字节）
	DbStorageBytes      int64       `json:"db_storage_bytes"      orm:"db_storage_bytes"      description:"本小时采样的数据层存储占用均值（字节）"`        // 本小时采样的数据层存储占用均值（字节）
	DbRu                int64       `json:"db_ru"                 orm:"db_ru"                 description:"本小时数据层读操作量（RU）"`             // 本小时数据层读操作量（RU）
	DbWu                int64       `json:"db_wu"                 orm:"db_wu"                 description:"本小时数据层写操作量（WU）"`             // 本小时数据层写操作量（WU）
	CostFnMicro         int64       `json:"cost_fn_micro"         orm:"cost_fn_micro"         description:"本小时云函数计算部分费用（微元）"`           // 本小时云函数计算部分费用（微元）
	CostDbMicro         int64       `json:"cost_db_micro"         orm:"cost_db_micro"         description:"本小时内置数据层部分费用（微元）"`           // 本小时内置数据层部分费用（微元）
	CostTotalMicro      int64       `json:"cost_total_micro"      orm:"cost_total_micro"      description:"本小时合计应付费用（微元）"`              // 本小时合计应付费用（微元）
	PricingSnapshotJson string      `json:"pricing_snapshot_json" orm:"pricing_snapshot_json" description:"结算时刻生效单价快照 JSON（用于历史对账）"`    // 结算时刻生效单价快照 JSON（用于历史对账）
	SettledAt           *gtime.Time `json:"settled_at"            orm:"settled_at"            description:"结算完成时间"`                     // 结算完成时间
	CreatedAt           *gtime.Time `json:"created_at"            orm:"created_at"            description:"创建时间"`                       // 创建时间
	UpdatedAt           *gtime.Time `json:"updated_at"            orm:"updated_at"            description:"更新时间"`                       // 更新时间
	StorageBytes        int64       `json:"storage_bytes"         orm:"storage_bytes"         description:"本小时采样的应用云存储占用容量（字节）"`        // 本小时采样的应用云存储占用容量（字节）
	StorageUploadOps    int64       `json:"storage_upload_ops"    orm:"storage_upload_ops"    description:"本小时应用云存储上传请求次数"`             // 本小时应用云存储上传请求次数
	StorageDownloadOps  int64       `json:"storage_download_ops"  orm:"storage_download_ops"  description:"本小时应用云存储下载请求次数"`             // 本小时应用云存储下载请求次数
	StorageEgressBytes  int64       `json:"storage_egress_bytes"  orm:"storage_egress_bytes"  description:"本小时应用云存储下载出网流量（字节）"`         // 本小时应用云存储下载出网流量（字节）
	StaticBytes         int64       `json:"static_bytes"          orm:"static_bytes"          description:"本小时采样的前端静态托管生效容量（字节）"`       // 本小时采样的前端静态托管生效容量（字节）
	StaticRequests      int64       `json:"static_requests"       orm:"static_requests"       description:"本小时前端静态托管访问次数"`              // 本小时前端静态托管访问次数
	StaticEgressBytes   int64       `json:"static_egress_bytes"   orm:"static_egress_bytes"   description:"本小时前端静态托管出网流量（字节）"`          // 本小时前端静态托管出网流量（字节）
	FnVcpuSec           float64     `json:"fn_vcpu_sec"           orm:"fn_vcpu_sec"           description:"本小时云函数活跃 CPU 使用量（vCPU·秒）"`   // 本小时云函数活跃 CPU 使用量（vCPU·秒）
	FnIdleVcpuSec       float64     `json:"fn_idle_vcpu_sec"      orm:"fn_idle_vcpu_sec"      description:"本小时云函数常驻保活 CPU 使用量（vCPU·秒）"` // 本小时云函数常驻保活 CPU 使用量（vCPU·秒）
}
