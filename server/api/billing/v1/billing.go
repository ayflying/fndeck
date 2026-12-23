package v1

import (
	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/service/billing"
)

// ==================== 个人计费与账单（已登录用户，仅查本人） ====================

// GetAccountReq 获取本人个人计费账户概览（含余额、体验金、信用额与实时预估）。
type GetAccountReq struct {
	g.Meta `path:"/billing/account" method:"get" tags:"计费中心" summary:"获取个人计费账户概览"`
}

// GetAccountRes 个人计费账户概览响应。
type GetAccountRes struct {
	Account billing.AccountSummary `json:"account"`
	Pricing billing.Config         `json:"pricing"`
}

// GetUsageReq 查询本人按量用量趋势与按应用拆解明细。
type GetUsageReq struct {
	g.Meta      `path:"/billing/usage" method:"get" tags:"计费中心" summary:"查询个人按量用量与账单明细"`
	Granularity string `in:"query" json:"granularity" d:"day" v:"in:hour,day,month" dc:"聚合粒度：hour / day / month"`
	Days        int    `in:"query" json:"days"        d:"30"  v:"min:1|max:365"     dc:"查询天数范围（1~365）"`
}

// GetUsageRes 个人按量用量与账单明细响应。
type GetUsageRes struct {
	Report billing.UsageReport `json:"report"`
}

// ListLedgerReq 分页查询本人资金与扣费流水。
type ListLedgerReq struct {
	g.Meta `path:"/billing/ledger" method:"get" tags:"计费中心" summary:"分页查询个人资金流水"`
	Limit  int `in:"query" json:"limit"  d:"30" v:"min:1|max:200" dc:"每页条数"`
	Offset int `in:"query" json:"offset" d:"0"  v:"min:0"         dc:"偏移量"`
}

// ListLedgerRes 个人资金流水响应。
type ListLedgerRes struct {
	Total int                      `json:"total"`
	Items []billing.LedgerItemView `json:"items"`
}

// ListLimitsReq 查询本人账号级与各应用级每日资源上限及今日进度。
type ListLimitsReq struct {
	g.Meta `path:"/billing/limits" method:"get" tags:"计费中心" summary:"查询每日资源上限及今日进度"`
}

// ListLimitsRes 每日资源上限列表响应。
type ListLimitsRes struct {
	Items []billing.LimitItemView `json:"items"`
}

// SaveLimitReq 新增或更新个人账号级（app_id=0）或单应用级资源防刷上限（覆盖云函数、云数据库、云存储、前端网页托管四大类）。
type SaveLimitReq struct {
	g.Meta                       `path:"/billing/limits" method:"put" tags:"计费中心" summary:"保存资源上限配置"`
	AppId                        int64   `json:"app_id"                           v:"min:0" dc:"目标应用 ID（0 表示个人账号全局上限）"`
	MaxDailyGbs                  float64 `json:"max_daily_gbs"                    v:"min:0" dc:"[兼容] 云函数每日最大 GBs（0 不限）"`
	MaxDailyInvocations          int64   `json:"max_daily_invocations"            v:"min:0" dc:"[兼容] 云函数每日最大调用次数（0 不限）"`
	MaxDailyEgressMb             int64   `json:"max_daily_egress_mb"              v:"min:0" dc:"[兼容] 每日合计出网流量 MB（0 不限）"`
	MaxDailyRu                   int64   `json:"max_daily_ru"                     v:"min:0" dc:"云数据库每日最大读操作 RU（0 不限）"`
	MaxDailyWu                   int64   `json:"max_daily_wu"                     v:"min:0" dc:"云数据库每日最大写操作 WU（0 不限）"`
	MaxStorageMb                 int64   `json:"max_storage_mb"                   v:"min:0" dc:"[兼容] 总累计存储容量 MB（0 不限）"`
	MaxMonthlyGbs                float64 `json:"max_monthly_gbs"                  v:"min:0" dc:"云函数每月最大资源使用量 GBs/月（0 不限）"`
	MaxMonthlyInvocations        int64   `json:"max_monthly_invocations"          v:"min:0" dc:"云函数每月最大调用次数 次/月（0 不限）"`
	MaxMonthlyFnEgressMb         int64   `json:"max_monthly_fn_egress_mb"         v:"min:0" dc:"云函数每月最大出网流量 MB/月（0 不限）"`
	MaxDbStorageMb               int64   `json:"max_db_storage_mb"                v:"min:0" dc:"云数据库最大容量 MB（0 不限）"`
	MaxDbCollections             int     `json:"max_db_collections"               v:"min:0" dc:"云数据库最大集合/数据表数量（0 不限）"`
	MaxDbIndexes                 int     `json:"max_db_indexes"                   v:"min:0" dc:"云数据库最大索引数量（0 不限）"`
	MaxCloudStorageMb            int64   `json:"max_cloud_storage_mb"             v:"min:0" dc:"云存储最大容量 MB（0 不限）"`
	MaxMonthlyStorageDownloadOps int64   `json:"max_monthly_storage_download_ops" v:"min:0" dc:"云存储每月最大下载操作次数 次/月（0 不限）"`
	MaxMonthlyStorageUploadOps   int64   `json:"max_monthly_storage_upload_ops"   v:"min:0" dc:"云存储每月最大上传操作次数 次/月（0 不限）"`
	MaxMonthlyStorageEgressMb    int64   `json:"max_monthly_storage_egress_mb"    v:"min:0" dc:"云存储每月最大出网流量 MB/月（0 不限）"`
	MaxStaticStorageMb           int64   `json:"max_static_storage_mb"            v:"min:0" dc:"前端网页托管最大容量 MB（0 不限）"`
	MaxMonthlyStaticEgressMb     int64   `json:"max_monthly_static_egress_mb"     v:"min:0" dc:"前端网页托管每月最大出网流量 MB/月（0 不限）"`
	Enabled                      bool    `json:"enabled"                                    dc:"是否启用该上限规则"`
}

// SaveLimitRes 保存每日资源上限响应。
type SaveLimitRes struct {
	Limit billing.LimitItemView `json:"limit"`
}

// ==================== 平台超管计费管理（仅 super_admin） ====================

// AdminGetConfigReq 读取平台按量计费全局定价与欠费策略配置。
type AdminGetConfigReq struct {
	g.Meta `path:"/admin/billing/config" method:"get" tags:"计费管理" summary:"获取按量计费全局定价配置"`
}

// AdminGetConfigRes 按量计费配置响应。
type AdminGetConfigRes struct {
	Config billing.Config `json:"config"`
}

// AdminSaveConfigReq 保存并热生效平台按量计费全局配置。
type AdminSaveConfigReq struct {
	g.Meta `path:"/admin/billing/config" method:"put" tags:"计费管理" summary:"保存并热生效按量计费全局配置"`
	Config billing.Config `json:"config" v:"required" dc:"按量计费完整配置"`
}

// AdminSaveConfigRes 保存按量计费配置响应。
type AdminSaveConfigRes struct {
	Config billing.Config `json:"config"`
}

// AdminOverviewReq 查询全平台按量计费消费总览。
type AdminOverviewReq struct {
	g.Meta `path:"/admin/billing/overview" method:"get" tags:"计费管理" summary:"查询全平台计费总览"`
	Days   int `in:"query" json:"days" d:"30" v:"min:1|max:365" dc:"统计天数（默认 30）"`
}

// AdminOverviewRes 全平台计费总览响应。
type AdminOverviewRes struct {
	Overview billing.AdminOverviewReport `json:"overview"`
}

// AdminListAccountsReq 列出全平台个人计费账户列表。
type AdminListAccountsReq struct {
	g.Meta  `path:"/admin/billing/accounts" method:"get" tags:"计费管理" summary:"获取全平台用户计费账户列表"`
	Keyword string `in:"query" json:"keyword" dc:"按用户名/邮箱/昵称筛选"`
}

// AdminListAccountsRes 全平台用户计费账户列表响应。
type AdminListAccountsRes struct {
	Items []billing.AccountSummary `json:"items"`
}

// AdminAdjustAccountReq 超管人工对指定用户执行调账、发体验金、调信用额或变更状态。
type AdminAdjustAccountReq struct {
	g.Meta      `path:"/admin/billing/accounts/{user_id}/adjust" method:"post" tags:"计费管理" summary:"人工调账/发体验金/调信用额度"`
	UserId      int64  `in:"path" v:"required|min:1"                                       dc:"目标用户 ID"`
	EntryType   string `json:"entry_type"   v:"required|in:admin_adjust,grant_credit,credit_limit" dc:"调账类型"`
	AmountMicro int64  `json:"amount_micro"                                                dc:"金额（微元，1元=1000000微元）"`
	Status      string `json:"status"       v:"in:active,frozen,"                          dc:"可选账户状态：active / frozen"`
	Remark      string `json:"remark"       v:"max-length:255"                             dc:"中文备注说明"`
}

// AdminAdjustAccountRes 人工调账响应。
type AdminAdjustAccountRes struct {
	Account billing.AccountSummary `json:"account"`
}

// AdminSettleNowReq 超管手动触发指定小时或上一小时的按量结算（方便运维验证）。
type AdminSettleNowReq struct {
	g.Meta       `path:"/admin/billing/settle-now" method:"post" tags:"计费管理" summary:"手动触发小时按量结算"`
	IncludeCurrent bool `json:"include_current" dc:"为 true 时立即结算当前进行中的小时，否则结算上一个整点小时"`
}

// AdminSettleNowRes 手动结算响应。
type AdminSettleNowRes struct {
	Result billing.SettleResult `json:"result"`
}
