// =================================================================================
// Code generated and maintained by GoFrame CLI tool. DO NOT EDIT.
// =================================================================================

package do

import (
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
)

// BillingUsageHourly is the golang structure of table billing_usage_hourly for DAO operations like Where/Data.
type BillingUsageHourly struct {
	g.Meta              `orm:"table:billing_usage_hourly, do:true"`
	Id                  any         // 小时账单主键 ID
	HourBucket          *gtime.Time // 整点小时槽位时间
	UserId              any         // 结算个人用户 ID（空间所有者）
	WorkspaceId         any         // 所属工作空间 ID
	AppId               any         // 对应应用 ID
	PoolId              any         // 结算时所属节点池 ID
	PoolMultiplier      any         // 结算时节点池费率倍率快照
	FnInvocations       any         // 本小时云函数有效调用次数
	FnGbs               any         // 本小时云函数活跃资源使用量（GBs）
	FnIdleGbs           any         // 本小时云函数常驻保活使用量（GBs）
	FnEgressBytes       any         // 本小时云函数网关出网流量（字节）
	DbStorageBytes      any         // 本小时采样的数据层存储占用均值（字节）
	DbRu                any         // 本小时数据层读操作量（RU）
	DbWu                any         // 本小时数据层写操作量（WU）
	CostFnMicro         any         // 本小时云函数计算部分费用（微元）
	CostDbMicro         any         // 本小时内置数据层部分费用（微元）
	CostTotalMicro      any         // 本小时合计应付费用（微元）
	PricingSnapshotJson any         // 结算时刻生效单价快照 JSON（用于历史对账）
	SettledAt           *gtime.Time // 结算完成时间
	CreatedAt           *gtime.Time // 创建时间
	UpdatedAt           *gtime.Time // 更新时间
	StorageBytes        any         // 本小时采样的应用云存储占用容量（字节）
	StorageUploadOps    any         // 本小时应用云存储上传请求次数
	StorageDownloadOps  any         // 本小时应用云存储下载请求次数
	StorageEgressBytes  any         // 本小时应用云存储下载出网流量（字节）
	StaticBytes         any         // 本小时采样的前端静态托管生效容量（字节）
	StaticRequests      any         // 本小时前端静态托管访问次数
	StaticEgressBytes   any         // 本小时前端静态托管出网流量（字节）
	FnVcpuSec           any         // 本小时云函数活跃 CPU 使用量（vCPU·秒）
	FnIdleVcpuSec       any         // 本小时云函数常驻保活 CPU 使用量（vCPU·秒）
}
