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
	Enabled                        bool               `json:"enabled"`                             // 计费总开关（关闭时仅停止出账与拦截）
	EnforceMode                    string             `json:"enforce_mode"`                        // record_only / enforce
	InitialFreeCreditMicro         int64              `json:"initial_free_credit_micro"`           // 新建个人账户默认赠送体验金（微元）
	MinHourlyGBs                   float64            `json:"min_hourly_gbs"`                      // 可选单应用每小时有调用时的最低保底内存 GBs（默认 0 不收保底）
	FnVCPUSecPriceYuan             float64            `json:"fn_vcpu_sec_price_yuan"`              // 云函数活跃 CPU 算力单价（元/vCPU·秒）
	FnIdleVCPUSecPriceYuan         float64            `json:"fn_idle_vcpu_sec_price_yuan"`         // 云函数常驻保活 CPU 单价（元/vCPU·秒）
	FnGBsPriceYuan                 float64            `json:"fn_gbs_price_yuan"`                   // 云函数活跃内存单价（元/GB·秒）
	FnIdleGBsPriceYuan             float64            `json:"fn_idle_gbs_price_yuan"`              // 云函数常驻保活内存单价（元/GB·秒）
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

// UsageMetrics 表示单个应用在某一时间桶内的完整资源用量（云函数双维度算力 + 内置数据层 + 云存储 + 前端静态托管）。
type UsageMetrics struct {
	FnInvocations      int64   `json:"fn_invocations"`
	FnVCPUSec          float64 `json:"fn_vcpu_sec"`
	FnIdleVCPUSec      float64 `json:"fn_idle_vcpu_sec"`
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

// DefaultConfig 返回与标准 Serverless 容器云双维度（vCPU·秒 + 内存 GB·秒）对齐的默认按量计费配置。
// 在默认单实例 0.5 vCPU + 256 MB (0.25 GB) 规格下：
//   - 活跃算力 = 0.5 × 0.000048 + 0.25 × 0.000016 = 0.000028 元/秒（与旧单维度 0.000027648 元/秒基本持平）；
//   - 常驻保活 = 0.5 × 0.000005 + 0.25 × 0.000002 = 0.000003 元/秒（与旧单维度 0.00000275 元/秒基本持平）；
//   - 高配 CPU（如 4 vCPU + 256 MB）按真实 vCPU 核数线性计费，杜绝“低内存高 CPU”套利。
func DefaultConfig() Config {
	return Config{
		Enabled:                        true,
		EnforceMode:                    EnforceModeRecordOnly,
		InitialFreeCreditMicro:         0,
		MinHourlyGBs:                   0,
		FnVCPUSecPriceYuan:             0.000048,
		FnIdleVCPUSecPriceYuan:         0.000005,
		FnGBsPriceYuan:                 0.000016,
		FnIdleGBsPriceYuan:             0.000002,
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

// UnmarshalConfigWithMigration 反序列化持久化的计费配置 JSON；
// 若命中升级前的旧单维度配置（不含 fn_vcpu_sec_price_yuan 字段），平滑将历史默认内存合并价拆分到双维度默认单价，
// 避免存量环境升级后出现“旧合并内存价 + 新 CPU 价”的双重计费。
func UnmarshalConfigWithMigration(raw []byte) (Config, error) {
	cfg := DefaultConfig()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, err
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawMap); err == nil {
		if _, hasVCPU := rawMap["fn_vcpu_sec_price_yuan"]; !hasVCPU {
			def := DefaultConfig()
			// 旧版默认综合单价 0.000110592 元/GBs（活跃）与 0.000011 元/GBs（常驻）平滑切换为新版纯内存单价
			if math.Abs(cfg.FnGBsPriceYuan-0.000110592) < 1e-9 {
				cfg.FnGBsPriceYuan = def.FnGBsPriceYuan
			}
			if math.Abs(cfg.FnIdleGBsPriceYuan-0.000011) < 1e-9 {
				cfg.FnIdleGBsPriceYuan = def.FnIdleGBsPriceYuan
			}
		}
	}
	return NormalizeConfig(cfg), nil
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
	clampNonNeg(&in.FnVCPUSecPriceYuan)
	clampNonNeg(&in.FnIdleVCPUSecPriceYuan)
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

	// 1. 云函数（活跃 CPU、常驻保活 CPU、活跃内存 GBs、常驻保活内存、调用次数、云函数出网流量），按节点池倍率折算
	fnYuan := (u.FnVCPUSec*cfg.FnVCPUSecPriceYuan +
		u.FnIdleVCPUSec*cfg.FnIdleVCPUSecPriceYuan +
		billableGBs*cfg.FnGBsPriceYuan +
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

// ParseAppResources 从 apps.scale_config_json 中提取单实例 CPU 核数、内存（MB）与最小常驻副本数。
func ParseAppResources(scaleConfigJSON string) (cpuCores float64, memoryMB int, minScale int) {
	cpuCores = 0.5
	memoryMB = 256
	minScale = 0
	if strings.TrimSpace(scaleConfigJSON) == "" {
		return cpuCores, memoryMB, minScale
	}
	var parsed struct {
		CPUCores float64 `json:"cpu_cores"`
		MemoryMB int     `json:"memory_mb"`
		MinScale int     `json:"min_scale"`
	}
	if err := json.Unmarshal([]byte(scaleConfigJSON), &parsed); err != nil {
		return cpuCores, memoryMB, minScale
	}
	if parsed.CPUCores > 0 && !math.IsNaN(parsed.CPUCores) && !math.IsInf(parsed.CPUCores, 0) {
		cpuCores = parsed.CPUCores
	}
	if parsed.MemoryMB >= 64 {
		memoryMB = parsed.MemoryMB
	}
	if parsed.MinScale > 0 {
		minScale = parsed.MinScale
	}
	return cpuCores, memoryMB, minScale
}

// ParseAppMemoryAndMinScale 兼容旧调用方：从 apps.scale_config_json 中提取单实例内存（MB）与最小常驻副本数。
func ParseAppMemoryAndMinScale(scaleConfigJSON string) (memoryMB int, minScale int) {
	_, memoryMB, minScale = ParseAppResources(scaleConfigJSON)
	return memoryMB, minScale
}
