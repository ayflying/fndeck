package billing

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

// AntiAbuseLimits 定义单层（平台全局总上限 或 统一单用户上限）的极简防刷阈值。
// 所有字段均不含静态存储容量或集合/索引数（容量由应用套餐管控），0 表示该维度不限。
type AntiAbuseLimits struct {
	MaxQPS           int64   `json:"max_qps"`            // 每秒最大请求数（瞬时频率防刷，0 不限）
	MaxDailyRequests int64   `json:"max_daily_requests"` // 每日最大请求/调用次数（函数 + 静态 + 存储，每日零点重置，0 不限）
	MaxDailyEgressMB int64   `json:"max_daily_egress_mb"` // 每日最大总出网流量（MB，函数 + 存储 + 静态合并，每日零点重置，0 不限）
	MaxDailyFnGBs    float64 `json:"max_daily_fn_gbs"`   // 每日最大云函数算力（GBs，每日零点重置，0 不限）
	MaxDailyDataOps  int64   `json:"max_daily_data_ops"` // 每日最大数据读写量（RU + WU 合计，每日零点重置，0 不限）
}

// AntiAbuseConfig 定义系统管理中的全局防刷保护动态配置（独立于计费总开关生效）。
type AntiAbuseConfig struct {
	Enabled bool            `json:"enabled"`  // 防刷保护总开关（关闭计费时仍可独立开启防刷）
	Global  AntiAbuseLimits `json:"global"`   // 平台全局总防刷上限（全站所有用户合并统计）
	PerUser AntiAbuseLimits `json:"per_user"` // 单用户统一防刷上限（单个用户全部应用合并统计）
}

// AntiAbuseTodayStats 返回平台今日全局实时消耗汇总，供系统管理页面校准防刷阈值。
type AntiAbuseTodayStats struct {
	Date             string  `json:"date"`
	TotalRequests    int64   `json:"total_requests"`
	TotalEgressBytes int64   `json:"total_egress_bytes"`
	TotalFnGBs       float64 `json:"total_fn_gbs"`
	TotalDataOps     int64   `json:"total_data_ops"`
}

// DefaultAntiAbuseConfig 返回默认开启的平台防刷基线配置（可在系统管理页自由修改或置 0 不限）。
func DefaultAntiAbuseConfig() AntiAbuseConfig {
	return AntiAbuseConfig{
		Enabled: true,
		Global: AntiAbuseLimits{
			MaxQPS:           500,
			MaxDailyRequests: 20_000_000,
			MaxDailyEgressMB: 204_800, // 200 GB / 天
			MaxDailyFnGBs:    2_000_000,
			MaxDailyDataOps:  20_000_000,
		},
		PerUser: AntiAbuseLimits{
			MaxQPS:           50,
			MaxDailyRequests: 2_000_000,
			MaxDailyEgressMB: 20_480, // 20 GB / 天
			MaxDailyFnGBs:    200_000,
			MaxDailyDataOps:  2_000_000,
		},
	}
}

// NormalizeAntiAbuseConfig 清洗防刷配置中的非法负数，保证各阈值 >= 0（0 代表不限）。
func NormalizeAntiAbuseConfig(in AntiAbuseConfig) AntiAbuseConfig {
	clamp := func(l AntiAbuseLimits) AntiAbuseLimits {
		if l.MaxQPS < 0 {
			l.MaxQPS = 0
		}
		if l.MaxDailyRequests < 0 {
			l.MaxDailyRequests = 0
		}
		if l.MaxDailyEgressMB < 0 {
			l.MaxDailyEgressMB = 0
		}
		if l.MaxDailyFnGBs < 0 {
			l.MaxDailyFnGBs = 0
		}
		if l.MaxDailyDataOps < 0 {
			l.MaxDailyDataOps = 0
		}
		return l
	}
	in.Global = clamp(in.Global)
	in.PerUser = clamp(in.PerUser)
	return in
}

var (
	antiAbuseMu  sync.RWMutex
	antiAbuseCfg = DefaultAntiAbuseConfig()
)

// CurrentAntiAbuseConfig 返回当前热生效的平台防刷配置快照。
func CurrentAntiAbuseConfig() AntiAbuseConfig {
	antiAbuseMu.RLock()
	defer antiAbuseMu.RUnlock()
	return antiAbuseCfg
}

// ApplyAntiAbuseConfig 热更新进程内生效的平台防刷配置（供启动加载与集群广播重载调用）。
func ApplyAntiAbuseConfig(cfg AntiAbuseConfig) {
	norm := NormalizeAntiAbuseConfig(cfg)
	antiAbuseMu.Lock()
	antiAbuseCfg = norm
	antiAbuseMu.Unlock()
}

// CheckAntiAbuseDaily 纯函数：校验单层（平台全局或单用户）的每日防刷总量阈值。
// 按请求类型精确匹配维度，避免无关资源互锁。
func CheckAntiAbuseDaily(limits AntiAbuseLimits, today TodayUsageSnapshot, scopeCode, scopeLabel, kind string) *BlockReason {
	const mb = int64(1024 * 1024)
	totalReq := today.FnInvocations + today.StorageUploadOps + today.StorageDownloadOps + today.StaticRequests
	totalEgress := today.FnEgressBytes + today.StorageEgressBytes + today.StaticEgressBytes
	totalDataOps := today.DBRU + today.DBWU

	switch kind {
	case CheckKindFunction:
		if limits.MaxDailyRequests > 0 && totalReq >= limits.MaxDailyRequests {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       fmt.Sprintf("ANTI_ABUSE_%s:daily_requests", scopeCode),
				Message:    fmt.Sprintf("已触发%s每日请求次数防刷上限（%d 次），次日零点自动重置", scopeLabel, limits.MaxDailyRequests),
			}
		}
		if limits.MaxDailyFnGBs > 0 && today.FnGBs >= limits.MaxDailyFnGBs {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       fmt.Sprintf("ANTI_ABUSE_%s:daily_fn_gbs", scopeCode),
				Message:    fmt.Sprintf("已触发%s每日云函数算力防刷上限（%.2f GBs），次日零点自动重置", scopeLabel, limits.MaxDailyFnGBs),
			}
		}
		if limits.MaxDailyEgressMB > 0 && totalEgress >= limits.MaxDailyEgressMB*mb {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       fmt.Sprintf("ANTI_ABUSE_%s:daily_egress", scopeCode),
				Message:    fmt.Sprintf("已触发%s每日总出网流量防刷上限（%d MB），次日零点自动重置", scopeLabel, limits.MaxDailyEgressMB),
			}
		}

	case CheckKindDataRead, CheckKindDataWrite:
		if limits.MaxDailyDataOps > 0 && totalDataOps >= limits.MaxDailyDataOps {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       fmt.Sprintf("ANTI_ABUSE_%s:daily_data_ops", scopeCode),
				Message:    fmt.Sprintf("已触发%s每日数据读写量防刷上限（%d RU/WU），次日零点自动重置", scopeLabel, limits.MaxDailyDataOps),
			}
		}

	case CheckKindStorageUpload:
		if limits.MaxDailyRequests > 0 && totalReq >= limits.MaxDailyRequests {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       fmt.Sprintf("ANTI_ABUSE_%s:daily_requests", scopeCode),
				Message:    fmt.Sprintf("已触发%s每日请求次数防刷上限（%d 次），次日零点自动重置", scopeLabel, limits.MaxDailyRequests),
			}
		}

	case CheckKindStorageDownload, CheckKindStaticRead:
		if limits.MaxDailyRequests > 0 && totalReq >= limits.MaxDailyRequests {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       fmt.Sprintf("ANTI_ABUSE_%s:daily_requests", scopeCode),
				Message:    fmt.Sprintf("已触发%s每日请求次数防刷上限（%d 次），次日零点自动重置", scopeLabel, limits.MaxDailyRequests),
			}
		}
		if limits.MaxDailyEgressMB > 0 && totalEgress >= limits.MaxDailyEgressMB*mb {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       fmt.Sprintf("ANTI_ABUSE_%s:daily_egress", scopeCode),
				Message:    fmt.Sprintf("已触发%s每日总出网流量防刷上限（%d MB），次日零点自动重置", scopeLabel, limits.MaxDailyEgressMB),
			}
		}
	}
	return nil
}

// CheckAntiAbuse 在请求入口执行独立的平台级与单用户级防刷熔断检查（不依赖计费开关）。
// 顺序：平台全局瞬时 QPS → 单用户瞬时 QPS → 平台全局每日防刷总量 → 单用户每日防刷总量。
func (m *Meter) CheckAntiAbuse(ctx context.Context, ownerUserID int64, kind string) *BlockReason {
	cfg := CurrentAntiAbuseConfig()
	if !cfg.Enabled {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	// 1. 瞬时每秒 QPS 防刷（仅对高频入口请求计数；静态站点发布写操作不计入 QPS 限流）
	if kind != CheckKindStaticWrite {
		if cfg.Global.MaxQPS > 0 {
			if m.incrQPSCounter(ctx, 0) > cfg.Global.MaxQPS {
				return &BlockReason{
					HTTPStatus: http.StatusTooManyRequests,
					Code:       "ANTI_ABUSE_GLOBAL:qps",
					Message:    fmt.Sprintf("平台当前总请求频率已触达防刷保护上限（%d QPS），请稍后重试", cfg.Global.MaxQPS),
				}
			}
		}
		if ownerUserID > 0 && cfg.PerUser.MaxQPS > 0 {
			if m.incrQPSCounter(ctx, ownerUserID) > cfg.PerUser.MaxQPS {
				return &BlockReason{
					HTTPStatus: http.StatusTooManyRequests,
					Code:       "ANTI_ABUSE_USER:qps",
					Message:    fmt.Sprintf("当前账号请求频率已触达单用户防刷保护上限（%d QPS），请稍后重试", cfg.PerUser.MaxQPS),
				}
			}
		}
	}

	// 2. 平台全局每日防刷总量检查
	if hasDailyAntiAbuseLimit(cfg.Global) {
		globalToday := m.GetGlobalTodayUsage(ctx)
		if reason := CheckAntiAbuseDaily(cfg.Global, globalToday, "GLOBAL", "平台全局", kind); reason != nil {
			if ownerUserID > 0 {
				m.dispatchLimitAlert(ownerUserID, 0, reason)
			}
			return reason
		}
	}

	// 3. 单用户每日防刷总量检查（该用户名下所有应用合并统计，纯内存/Redis 计数零查库）
	if ownerUserID > 0 && hasDailyAntiAbuseLimit(cfg.PerUser) {
		userToday := m.GetUserTodayCounters(ctx, ownerUserID)
		if reason := CheckAntiAbuseDaily(cfg.PerUser, userToday, "USER", "单用户", kind); reason != nil {
			m.dispatchLimitAlert(ownerUserID, 0, reason)
			return reason
		}
	}
	return nil
}

func hasDailyAntiAbuseLimit(l AntiAbuseLimits) bool {
	return l.MaxDailyRequests > 0 || l.MaxDailyEgressMB > 0 || l.MaxDailyFnGBs > 0 || l.MaxDailyDataOps > 0
}

// incrQPSCounter 对当前 Unix 秒窗口执行原子 +1 计数（userID=0 表示平台全局，>0 表示单用户）。
// 集群模式下使用 Redis INCR + 2s 过期保证多副本一致；无 Redis 时自动降级进程内内存计数。
func (m *Meter) incrQPSCounter(ctx context.Context, userID int64) int64 {
	sec := time.Now().Unix()
	if rdb := redisclient.Default(); rdb != nil {
		var key string
		if userID <= 0 {
			key = fmt.Sprintf("fnd:aa:qps:global:%d", sec)
		} else {
			key = fmt.Sprintf("fnd:aa:qps:u:%d:%d", userID, sec)
		}
		pipe := rdb.Pipeline()
		incrCmd := pipe.Incr(ctx, key)
		pipe.Expire(ctx, key, 2*time.Second)
		_, _ = pipe.Exec(ctx)
		return incrCmd.Val()
	}

	m.qpsMu.Lock()
	defer m.qpsMu.Unlock()
	if m.qpsGlobal == nil {
		m.qpsGlobal = make(map[int64]int64)
	}
	if m.qpsUser == nil {
		m.qpsUser = make(map[string]int64)
	}
	// 定期清理过期 2 秒以上的窗口键，防止内存增长
	if sec != m.qpsLastPruneSec {
		cutoff := sec - 2
		for s := range m.qpsGlobal {
			if s < cutoff {
				delete(m.qpsGlobal, s)
			}
		}
		if len(m.qpsUser) > 256 {
			m.qpsUser = make(map[string]int64)
		}
		m.qpsLastPruneSec = sec
	}
	if userID <= 0 {
		m.qpsGlobal[sec]++
		return m.qpsGlobal[sec]
	}
	uk := fmt.Sprintf("%d:%d", sec, userID)
	m.qpsUser[uk]++
	return m.qpsUser[uk]
}

// GetGlobalTodayStats 返回平台今日全局防刷实时消耗统计（供系统管理页面展示与校准参考）。
func (m *Meter) GetGlobalTodayStats(ctx context.Context) AntiAbuseTodayStats {
	today := m.GetGlobalTodayUsage(ctx)
	return AntiAbuseTodayStats{
		Date:             time.Now().Format("2006-01-02"),
		TotalRequests:    today.FnInvocations + today.StorageUploadOps + today.StorageDownloadOps + today.StaticRequests,
		TotalEgressBytes: today.FnEgressBytes + today.StorageEgressBytes + today.StaticEgressBytes,
		TotalFnGBs:       today.FnGBs,
		TotalDataOps:     today.DBRU + today.DBWU,
	}
}
