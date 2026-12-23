// Package billing 实现个人账号按量计费引擎、每日资源上限防刷与每小时自动结算。
// 金额统一采用整数微元（1 元 = 1,000,000 微元）存储与运算，避免浮点精度漂移。
package billing

import (
	"encoding/json"
	"math"
	"strings"
	"sync"
)

const (
	// MicroPerYuan 1 元对应的微元数量（精度 10^-6 元）。
	MicroPerYuan int64 = 1_000_000

	// 欠费管控模式：record_only 仅记账不拦截；enforce 余额+体验金+信用额<=0 时返回 402 并休眠常驻应用。
	EnforceModeRecordOnly = "record_only"
	EnforceModeEnforce    = "enforce"

	// 个人计费账户状态
	AccountStatusActive  = "active"
	AccountStatusOverdue = "overdue"
	AccountStatusFrozen  = "frozen"

	// 不可变资金流水类型
	LedgerTypeUsageCharge  = "usage_charge"
	LedgerTypeAdminAdjust  = "admin_adjust"
	LedgerTypeGrantCredit  = "grant_credit"
	LedgerTypeCreditLimit  = "credit_limit"
	LedgerTypeRecharge     = "recharge"
	LedgerTypePlanPurchase = "plan_purchase"
	LedgerTypePlanRefund   = "plan_refund"

	// 资源上限校验资源类型（覆盖云函数、云数据库、云存储、前端网页托管四大类）
	CheckKindFunction        = "fn"
	CheckKindDataRead        = "db_read"
	CheckKindDataWrite       = "db_write"
	CheckKindStorageUpload   = "storage_upload"
	CheckKindStorageDownload = "storage_download"
	CheckKindStaticRead      = "static_read"
	CheckKindStaticWrite     = "static_write"

	bytesPerGB = 1024.0 * 1024.0 * 1024.0
)

// Config 定义可通过系统管理热更新的全局按量计费配置。
type Config struct {
	Enabled                bool               `json:"enabled"`                   // 计费总开关（关闭时仅停止出账与拦截）
	EnforceMode            string             `json:"enforce_mode"`              // record_only / enforce
	InitialFreeCreditMicro int64              `json:"initial_free_credit_micro"` // 新建个人账户默认赠送体验金（微元）
	MinHourlyGBs           float64            `json:"min_hourly_gbs"`            // 可选单应用每小时有调用时的最低保底 GBs（默认 0 不收保底）
	FnGBsPriceYuan                 float64            `json:"fn_gbs_price_yuan"`                   // 云函数活跃资源单价（元/GBs）
	FnIdleGBsPriceYuan             float64            `json:"fn_idle_gbs_price_yuan"`              // 云函数常驻保活单价（元/GBs）
	FnInvocPricePer10kYuan         float64            `json:"fn_invoc_price_per_10k_yuan"`         // 云函数调用次数单价（元/万次）
	FnEgressPricePerGBYuan         float64            `json:"fn_egress_price_per_gb_yuan"`         // 云函数公网出网流量单价（元/GB）
	DBStoragePriceGBDay            float64            `json:"db_storage_price_gb_day"`             // 云数据库存储容量单价（元/GB·天）
	DBRUPricePer10kYuan            float64            `json:"db_ru_price_per_10k_yuan"`            // 云数据库读操作单价（元/万 RU）
	DBWUPricePer10kYuan            float64            `json:"db_wu_price_per_10k_yuan"`            // 云数据库写操作单价（元/万 WU）
	StoragePriceGBDay              float64            `json:"storage_price_gb_day"`                // 云存储容量单价（元/GB·天）
	StorageDownloadPricePer10kYuan float64            `json:"storage_download_price_per_10k_yuan"` // 云存储下载操作单价（元/万次）
	StorageUploadPricePer10kYuan   float64            `json:"storage_upload_price_per_10k_yuan"`   // 云存储上传操作单价（元/万次）
	StorageEgressPricePerGBYuan    float64            `json:"storage_egress_price_per_gb_yuan"`    // 云存储出网流量单价（元/GB）
	StaticPriceGBDay               float64            `json:"static_price_gb_day"`                 // 前端网页托管容量单价（元/GB·天）
	StaticEgressPricePerGBYuan     float64            `json:"static_egress_price_per_gb_yuan"`     // 前端网页托管流量单价（元/GB）
	PoolMultipliers                map[string]float64 `json:"pool_multipliers"`                    // 按节点池 ID（字符串键）配置费率倍率，缺省为 1.0，免费池可设 0
}

// UsageMetrics 表示单个应用在某一时间桶内的完整资源用量（云函数 + 内置数据层 + 云存储 + 前端静态托管）。
type UsageMetrics struct {
	FnInvocations      int64   `json:"fn_invocations"`
	FnGBs              float64 `json:"fn_gbs"`
	FnIdleGBs          float64 `json:"fn_idle_gbs"`
	FnEgressBytes      int64   `json:"fn_egress_bytes"`
	DBStorageBytes     int64   `json:"db_storage_bytes"`
	DBRU               int64   `json:"db_ru"`
	DBWU               int64   `json:"db_wu"`
	StorageBytes       int64   `json:"storage_bytes"`
	StorageUploadOps   int64   `json:"storage_upload_ops"`
	StorageDownloadOps int64   `json:"storage_download_ops"`
	StorageEgressBytes int64   `json:"storage_egress_bytes"`
	StaticBytes        int64   `json:"static_bytes"`
	StaticRequests     int64   `json:"static_requests"`
	StaticEgressBytes  int64   `json:"static_egress_bytes"`
}

// CostBreakdown 表示按量计价拆分后的费用结果（微元）。
type CostBreakdown struct {
	CostFnMicro    int64 `json:"cost_fn_micro"`
	CostDBMicro    int64 `json:"cost_db_micro"`
	CostTotalMicro int64 `json:"cost_total_micro"`
}

var (
	cfgMu      sync.RWMutex
	currentCfg = DefaultConfig()
)

// DefaultConfig 返回与标准按量单价表对齐的默认按量计费配置。
func DefaultConfig() Config {
	return Config{
		Enabled:                        true,
		EnforceMode:                    EnforceModeRecordOnly,
		InitialFreeCreditMicro:         0,
		MinHourlyGBs:                   0,
		FnGBsPriceYuan:                 0.000110592,
		FnIdleGBsPriceYuan:             0.000011,
		FnInvocPricePer10kYuan:         0.0133,
		FnEgressPricePerGBYuan:         0.80,
		DBStoragePriceGBDay:            0.07,
		DBRUPricePer10kYuan:            0.015,
		DBWUPricePer10kYuan:            0.05,
		StoragePriceGBDay:              0.0043,
		StorageDownloadPricePer10kYuan: 0.01,
		StorageUploadPricePer10kYuan:   0.01,
		StorageEgressPricePerGBYuan:    0.18,
		StaticPriceGBDay:               0.0043,
		StaticEgressPricePerGBYuan:     0.18,
		PoolMultipliers:                map[string]float64{},
	}
}

// NormalizeConfig 兜底规范化配置参数，避免负数单价或非法模式污染账单。
func NormalizeConfig(in Config) Config {
	mode := strings.TrimSpace(strings.ToLower(in.EnforceMode))
	if mode != EnforceModeEnforce {
		mode = EnforceModeRecordOnly
	}
	in.EnforceMode = mode
	if in.InitialFreeCreditMicro < 0 {
		in.InitialFreeCreditMicro = 0
	}
	if in.MinHourlyGBs < 0 {
		in.MinHourlyGBs = 0
	}
	clampNonNeg := func(v *float64) {
		if *v < 0 || math.IsNaN(*v) || math.IsInf(*v, 0) {
			*v = 0
		}
	}
	clampNonNeg(&in.FnGBsPriceYuan)
	clampNonNeg(&in.FnIdleGBsPriceYuan)
	clampNonNeg(&in.FnInvocPricePer10kYuan)
	clampNonNeg(&in.FnEgressPricePerGBYuan)
	clampNonNeg(&in.DBStoragePriceGBDay)
	clampNonNeg(&in.DBRUPricePer10kYuan)
	clampNonNeg(&in.DBWUPricePer10kYuan)
	clampNonNeg(&in.StoragePriceGBDay)
	clampNonNeg(&in.StorageDownloadPricePer10kYuan)
	clampNonNeg(&in.StorageUploadPricePer10kYuan)
	clampNonNeg(&in.StorageEgressPricePerGBYuan)
	clampNonNeg(&in.StaticPriceGBDay)
	clampNonNeg(&in.StaticEgressPricePerGBYuan)

	cleanMult := make(map[string]float64, len(in.PoolMultipliers))
	for k, v := range in.PoolMultipliers {
		key := strings.TrimSpace(k)
		if key == "" || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		cleanMult[key] = v
	}
	in.PoolMultipliers = cleanMult
	return in
}

// CurrentConfig 返回当前内存生效的计费配置副本（线程安全）。
func CurrentConfig() Config {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	out := currentCfg
	out.PoolMultipliers = make(map[string]float64, len(currentCfg.PoolMultipliers))
	for k, v := range currentCfg.PoolMultipliers {
		out.PoolMultipliers[k] = v
	}
	return out
}

// ApplyConfig 热应用最新计费配置（由 sysconfig 启动加载或超管保存时调用）。
func ApplyConfig(cfg Config) {
	norm := NormalizeConfig(cfg)
	cfgMu.Lock()
	currentCfg = norm
	cfgMu.Unlock()
}

// PoolMultiplier 返回指定节点池的费率倍率（未配置时默认 1.0）。
func (c Config) PoolMultiplier(poolID string) float64 {
	if c.PoolMultipliers != nil {
		if mult, ok := c.PoolMultipliers[strings.TrimSpace(poolID)]; ok && mult >= 0 {
			return mult
		}
	}
	return 1.0
}

// CalculateHourlyCost 按单小时资源用量、当前单价配置与节点池倍率计算应付微元费用。
// 说明：
//   - 云函数 4 项均乘以节点池倍率（例如免费测试池设 0.0 则云函数费用为 0）；
//   - 数据层 3 项使用平台统一单价；
//   - 存储容量按单小时占 1/24 天折算。
func CalculateHourlyCost(u UsageMetrics, cfg Config, poolMultiplier float64) CostBreakdown {
	if poolMultiplier < 0 || math.IsNaN(poolMultiplier) {
		poolMultiplier = 1.0
	}
	billableGBs := u.FnGBs
	if u.FnInvocations > 0 && cfg.MinHourlyGBs > 0 && billableGBs < cfg.MinHourlyGBs {
		billableGBs = cfg.MinHourlyGBs
	}

	// 1. 云函数（活跃 GBs、常驻保活、调用次数、云函数出网流量），按节点池倍率折算
	fnYuan := (billableGBs*cfg.FnGBsPriceYuan +
		u.FnIdleGBs*cfg.FnIdleGBsPriceYuan +
		(float64(u.FnInvocations)/10000.0)*cfg.FnInvocPricePer10kYuan +
		(float64(u.FnEgressBytes)/bytesPerGB)*cfg.FnEgressPricePerGBYuan) * poolMultiplier

	// 2. 数据层 + 云存储 + 前端网页托管（各自独立单价，容量按单小时占 1/24 天折算，归入数据与托管账项）
	dbYuan := (float64(u.DBStorageBytes)/bytesPerGB/24.0)*cfg.DBStoragePriceGBDay +
		(float64(u.DBRU)/10000.0)*cfg.DBRUPricePer10kYuan +
		(float64(u.DBWU)/10000.0)*cfg.DBWUPricePer10kYuan +
		(float64(u.StorageBytes)/bytesPerGB/24.0)*cfg.StoragePriceGBDay +
		(float64(u.StorageDownloadOps)/10000.0)*cfg.StorageDownloadPricePer10kYuan +
		(float64(u.StorageUploadOps)/10000.0)*cfg.StorageUploadPricePer10kYuan +
		(float64(u.StorageEgressBytes)/bytesPerGB)*cfg.StorageEgressPricePerGBYuan +
		(float64(u.StaticBytes)/bytesPerGB/24.0)*cfg.StaticPriceGBDay +
		(float64(u.StaticEgressBytes)/bytesPerGB)*cfg.StaticEgressPricePerGBYuan

	fnMicro := yuanToMicro(fnYuan)
	dbMicro := yuanToMicro(dbYuan)
	return CostBreakdown{
		CostFnMicro:    fnMicro,
		CostDBMicro:    dbMicro,
		CostTotalMicro: fnMicro + dbMicro,
	}
}

func yuanToMicro(yuan float64) int64 {
	if yuan <= 0 || math.IsNaN(yuan) || math.IsInf(yuan, 0) {
		return 0
	}
	return int64(math.Round(yuan * float64(MicroPerYuan)))
}

// CalcReadUnits 按每 4KB 向上取整计算数据层读操作单位 RU（单次至少计 1 RU）。
func CalcReadUnits(bytes int64) int64 {
	if bytes <= 0 {
		return 1
	}
	const unit = 4 * 1024
	return (bytes + unit - 1) / unit
}

// CalcWriteUnits 按每 1KB 向上取整计算数据层写操作单位 WU（单次至少计 1 WU）。
func CalcWriteUnits(bytes int64) int64 {
	if bytes <= 0 {
		return 1
	}
	const unit = 1024
	return (bytes + unit - 1) / unit
}

// IsReadOnlySQL 判断 SQL 请求体中的主语句是否属于纯只读查询（用于区分 RU 与 WU）。
func IsReadOnlySQL(rawBody []byte) bool {
	var payload struct {
		SQL string `json:"sql"`
	}
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		return false
	}
	sqlText := strings.TrimSpace(payload.SQL)
	if sqlText == "" {
		return false
	}
	// 去除前导行注释或块注释
	for {
		if strings.HasPrefix(sqlText, "--") {
			if idx := strings.IndexByte(sqlText, '\n'); idx >= 0 {
				sqlText = strings.TrimSpace(sqlText[idx+1:])
				continue
			}
			return false
		}
		if strings.HasPrefix(sqlText, "/*") {
			if idx := strings.Index(sqlText, "*/"); idx >= 0 {
				sqlText = strings.TrimSpace(sqlText[idx+2:])
				continue
			}
			return false
		}
		break
	}
	upper := strings.ToUpper(sqlText)
	return strings.HasPrefix(upper, "SELECT ") ||
		strings.HasPrefix(upper, "SELECT\t") ||
		strings.HasPrefix(upper, "SELECT\n") ||
		strings.HasPrefix(upper, "SHOW ") ||
		strings.HasPrefix(upper, "EXPLAIN ") ||
		strings.HasPrefix(upper, "WITH ")
}

// ParseAppMemoryAndMinScale 从 apps.scale_config_json 中提取单实例内存（MB）与最小常驻副本数。
func ParseAppMemoryAndMinScale(scaleConfigJSON string) (memoryMB int, minScale int) {
	memoryMB = 256
	minScale = 0
	if strings.TrimSpace(scaleConfigJSON) == "" {
		return memoryMB, minScale
	}
	var parsed struct {
		MemoryMB int `json:"memory_mb"`
		MinScale int `json:"min_scale"`
	}
	if err := json.Unmarshal([]byte(scaleConfigJSON), &parsed); err != nil {
		return memoryMB, minScale
	}
	if parsed.MemoryMB >= 64 {
		memoryMB = parsed.MemoryMB
	}
	if parsed.MinScale > 0 {
		minScale = parsed.MinScale
	}
	return memoryMB, minScale
}
