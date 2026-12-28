package billing

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
)

// AccountSummary 表示个人计费账户概览（含本月已出账与当前小时实时预估）。
type AccountSummary struct {
	UserID                 int64  `json:"user_id"`
	Username               string `json:"username"`
	DisplayName            string `json:"display_name"`
	BalanceMicro           int64  `json:"balance_micro"`
	FreeCreditMicro        int64  `json:"free_credit_micro"`
	CreditLimitMicro       int64  `json:"credit_limit_micro"`
	AvailableMicro         int64  `json:"available_micro"`
	TotalConsumedMicro     int64  `json:"total_consumed_micro"`
	MonthConsumedMicro     int64  `json:"month_consumed_micro"`
	CurrentHourEstMicro    int64  `json:"current_hour_est_micro"`
	Status                 string `json:"status"`
	OverdueSince           string `json:"overdue_since"`
	EnforceMode            string `json:"enforce_mode"`
	BillingEnabled         bool   `json:"billing_enabled"`
	CurrentMonthSettledCnt int    `json:"current_month_settled_cnt"`
}

// LimitItemView 表示一条资源防刷上限规则及今日/本月实时已用进度。
type LimitItemView struct {
	Id                           int64              `json:"id"`
	UserID                       int64              `json:"user_id"`
	AppID                        int64              `json:"app_id"`
	AppLabel                     string             `json:"app_label"`
	MaxDailyVCPUSec              float64            `json:"max_daily_vcpu_sec"`
	MaxDailyGBs                  float64            `json:"max_daily_gbs"`
	MaxDailyInvocations          int64              `json:"max_daily_invocations"`
	MaxDailyEgressMB             int64              `json:"max_daily_egress_mb"`
	MaxDailyRU                   int64              `json:"max_daily_ru"`
	MaxDailyWU                   int64              `json:"max_daily_wu"`
	MaxStorageMB                 int64              `json:"max_storage_mb"`
	MaxMonthlyVCPUSec            float64            `json:"max_monthly_vcpu_sec"`
	MaxMonthlyGBs                float64            `json:"max_monthly_gbs"`
	MaxMonthlyInvocations        int64              `json:"max_monthly_invocations"`
	MaxMonthlyFnEgressMB         int64              `json:"max_monthly_fn_egress_mb"`
	MaxDBStorageMB               int64              `json:"max_db_storage_mb"`
	MaxDBCollections             int                `json:"max_db_collections"`
	MaxDBIndexes                 int                `json:"max_db_indexes"`
	MaxCloudStorageMB            int64              `json:"max_cloud_storage_mb"`
	MaxMonthlyStorageDownloadOps int64              `json:"max_monthly_storage_download_ops"`
	MaxMonthlyStorageUploadOps   int64              `json:"max_monthly_storage_upload_ops"`
	MaxMonthlyStorageEgressMB    int64              `json:"max_monthly_storage_egress_mb"`
	MaxStaticStorageMB           int64              `json:"max_static_storage_mb"`
	MaxMonthlyStaticEgressMB     int64              `json:"max_monthly_static_egress_mb"`
	Enabled                      bool               `json:"enabled"`
	Today                        TodayUsageSnapshot `json:"today"`
	Month                        MonthUsageSnapshot `json:"month"`
	UpdatedAt                    string             `json:"updated_at"`
}

// SaveLimitInput 表示保存账号级或应用级资源防刷上限的参数。
type SaveLimitInput struct {
	AppID                        int64
	MaxDailyVCPUSec              float64
	MaxDailyGBs                  float64
	MaxDailyInvocations          int64
	MaxDailyEgressMB             int64
	MaxDailyRU                   int64
	MaxDailyWU                   int64
	MaxStorageMB                 int64
	MaxMonthlyVCPUSec            float64
	MaxMonthlyGBs                float64
	MaxMonthlyInvocations        int64
	MaxMonthlyFnEgressMB         int64
	MaxDBStorageMB               int64
	MaxDBCollections             int
	MaxDBIndexes                 int
	MaxCloudStorageMB            int64
	MaxMonthlyStorageDownloadOps int64
	MaxMonthlyStorageUploadOps   int64
	MaxMonthlyStorageEgressMB    int64
	MaxStaticStorageMB           int64
	MaxMonthlyStaticEgressMB     int64
	Enabled                      bool
}

// LedgerItemView 表示一条面向前端展示的资金流水记录。
type LedgerItemView struct {
	Id                   int64  `json:"id"`
	UserID               int64  `json:"user_id"`
	EntryType            string `json:"entry_type"`
	AmountMicro          int64  `json:"amount_micro"`
	FreeCreditDeltaMicro int64  `json:"free_credit_delta_micro"`
	BalanceAfterMicro    int64  `json:"balance_after_micro"`
	FreeCreditAfterMicro int64  `json:"free_credit_after_micro"`
	RefKey               string `json:"ref_key"`
	OperatorUserID       int64  `json:"operator_user_id"`
	Remark               string `json:"remark"`
	CreatedAt            string `json:"created_at"`
}

// AdjustInput 表示超管手动调账、发体验金、调信用额或变更账户状态的请求参数。
type AdjustInput struct {
	EntryType        string // admin_adjust / grant_credit / credit_limit
	AmountMicro      int64  // admin_adjust 时增减余额；grant_credit 时增减体验金；credit_limit 时设置为新信用额度
	Status           string // 可选：active / frozen
	Remark           string
	OperatorUserID   int64
	OperatorUsername string
}

// Service 提供计费账户管理、账单查询、每日上限管理与结算能力。
type Service struct {
	meter *Meter
}

// New 创建计费业务服务实例。
func New() *Service {
	return &Service{
		meter: DefaultMeter(),
	}
}

// EnsureAccount 确保个人计费账户已初始化（新开账户自动发放配置的初始体验金并记账本流水）。
func (s *Service) EnsureAccount(ctx context.Context, userID int64) (*entity.UserBillingAccounts, error) {
	if userID <= 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "无效的用户 ID")
	}
	var existing *entity.UserBillingAccounts
	if err := dao.UserBillingAccounts.Ctx(ctx).Where(do.UserBillingAccounts{UserId: userID}).Scan(&existing); err != nil {
		return nil, gerror.Wrap(err, "查询个人计费账户失败")
	}
	if existing != nil {
		return existing, nil
	}

	initFree := CurrentConfig().InitialFreeCreditMicro
	err := dao.UserBillingAccounts.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		var check *entity.UserBillingAccounts
		if err := dao.UserBillingAccounts.Ctx(ctx).TX(tx).Where(do.UserBillingAccounts{UserId: userID}).Scan(&check); err != nil {
			return err
		}
		if check != nil {
			existing = check
			return nil
		}
		_, err := dao.UserBillingAccounts.Ctx(ctx).TX(tx).Data(do.UserBillingAccounts{
			UserId:             userID,
			BalanceMicro:       0,
			FreeCreditMicro:    initFree,
			CreditLimitMicro:   0,
			TotalConsumedMicro: 0,
			Status:             AccountStatusActive,
		}).Insert()
		if err != nil {
			return err
		}
		if initFree > 0 {
			_, err = dao.BillingLedger.Ctx(ctx).TX(tx).Data(do.BillingLedger{
				UserId:               userID,
				EntryType:            LedgerTypeGrantCredit,
				AmountMicro:          0,
				FreeCreditDeltaMicro: initFree,
				BalanceAfterMicro:    0,
				FreeCreditAfterMicro: initFree,
				RefKey:               fmt.Sprintf("init_grant:u%d", userID),
				OperatorUserId:       0,
				Remark:               "新用户开通计费账户自动发放初始体验金",
			}).Insert()
			if err != nil {
				return err
			}
		}
		return dao.UserBillingAccounts.Ctx(ctx).TX(tx).Where(do.UserBillingAccounts{UserId: userID}).Scan(&existing)
	})
	if err != nil {
		// 并发初始化冲突时兜底重读
		var retry *entity.UserBillingAccounts
		if readErr := dao.UserBillingAccounts.Ctx(ctx).Where(do.UserBillingAccounts{UserId: userID}).Scan(&retry); readErr == nil && retry != nil {
			return retry, nil
		}
		return nil, gerror.Wrap(err, "初始化个人计费账户失败")
	}
	return existing, nil
}

// GetAccountSummary 返回个人计费账户完整概览（含本月已出账消费与当前小时实时预估）。
func (s *Service) GetAccountSummary(ctx context.Context, userID int64) (*AccountSummary, error) {
	acct, err := s.EnsureAccount(ctx, userID)
	if err != nil {
		return nil, err
	}
	var userRec *entity.Users
	_ = dao.Users.Ctx(ctx).Where(do.Users{Id: userID}).Scan(&userRec)

	now := time.Now()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	cols := dao.BillingUsageHourly.Columns()

	var monthRows []*entity.BillingUsageHourly
	_ = dao.BillingUsageHourly.Ctx(ctx).
		Where(do.BillingUsageHourly{UserId: userID}).
		WhereGTE(cols.HourBucket, monthStart).
		Scan(&monthRows)

	var monthConsumed int64
	for _, r := range monthRows {
		monthConsumed += r.CostTotalMicro
	}

	cfg := CurrentConfig()
	curHourEst := s.estimateCurrentHourCostForUser(ctx, userID, cfg)

	summary := &AccountSummary{
		UserID:                 userID,
		BalanceMicro:           acct.BalanceMicro,
		FreeCreditMicro:        acct.FreeCreditMicro,
		CreditLimitMicro:       acct.CreditLimitMicro,
		AvailableMicro:         acct.BalanceMicro + acct.FreeCreditMicro + acct.CreditLimitMicro,
		TotalConsumedMicro:     acct.TotalConsumedMicro,
		MonthConsumedMicro:     monthConsumed,
		CurrentHourEstMicro:    curHourEst,
		Status:                 acct.Status,
		EnforceMode:            cfg.EnforceMode,
		BillingEnabled:         cfg.Enabled,
		CurrentMonthSettledCnt: len(monthRows),
	}
	if userRec != nil {
		summary.Username = userRec.Username
		summary.DisplayName = userRec.DisplayName
	}
	if acct.OverdueSince != nil {
		summary.OverdueSince = acct.OverdueSince.Format("Y-m-d H:i:s")
	}
	return summary, nil
}

func (s *Service) estimateCurrentHourCostForUser(ctx context.Context, userID int64, cfg Config) int64 {
	if !cfg.Enabled {
		return 0
	}
	now := time.Now()
	curHour := now.Truncate(time.Hour)
	items := s.meter.SnapshotHourUsages(ctx, now)
	var total int64
	for _, item := range items {
		if item.UserID != userID {
			continue
		}
		u := item.UsageMetrics
		capSnap := s.meter.GetAppCapacity(item.AppID)
		u.DBStorageBytes = capSnap.DBBytes
		u.StorageBytes = capSnap.StorageBytes
		u.StaticBytes = capSnap.StaticBytes
		allowance := s.loadAppAllowanceForHour(ctx, item.AppID, curHour)
		billable := ConsumeRemainingAllowance(allowance, u)
		mult := cfg.PoolMultiplier(fmt.Sprintf("%d", item.PoolID))
		cost := CalculateHourlyCost(billable, cfg, mult)
		total += cost.CostTotalMicro
	}
	return total
}

// ListLedger 分页查询个人不可变资金流水。
func (s *Service) ListLedger(ctx context.Context, userID int64, limit, offset int) ([]LedgerItemView, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	if offset < 0 {
		offset = 0
	}
	m := dao.BillingLedger.Ctx(ctx).Where(do.BillingLedger{UserId: userID})
	total, err := m.Count()
	if err != nil {
		return nil, 0, gerror.Wrap(err, "统计资金流水总数失败")
	}
	var rows []*entity.BillingLedger
	if err = m.OrderDesc(dao.BillingLedger.Columns().Id).Limit(limit).Offset(offset).Scan(&rows); err != nil {
		return nil, 0, gerror.Wrap(err, "查询资金流水失败")
	}
	out := make([]LedgerItemView, 0, len(rows))
	for _, r := range rows {
		created := ""
		if r.CreatedAt != nil {
			created = r.CreatedAt.Format("Y-m-d H:i:s")
		}
		out = append(out, LedgerItemView{
			Id:                   r.Id,
			UserID:               r.UserId,
			EntryType:            r.EntryType,
			AmountMicro:          r.AmountMicro,
			FreeCreditDeltaMicro: r.FreeCreditDeltaMicro,
			BalanceAfterMicro:    r.BalanceAfterMicro,
			FreeCreditAfterMicro: r.FreeCreditAfterMicro,
			RefKey:               r.RefKey,
			OperatorUserID:       r.OperatorUserId,
			Remark:               r.Remark,
			CreatedAt:            created,
		})
	}
	return out, total, nil
}

// ListLimits 查询个人账号级全局上限及名下各应用的每日资源上限与今日进度。
func (s *Service) ListLimits(ctx context.Context, userID int64) ([]LimitItemView, error) {
	var rows []*entity.BillingDailyLimits
	if err := dao.BillingDailyLimits.Ctx(ctx).
		Where(do.BillingDailyLimits{UserId: userID}).
		OrderAsc(dao.BillingDailyLimits.Columns().AppId).
		Scan(&rows); err != nil {
		return nil, gerror.Wrap(err, "查询每日资源上限失败")
	}

	// 汇总该用户拥有空间下的应用名称，便于前端友好展示
	appLabels := s.loadOwnedAppLabels(ctx, userID)
	out := make([]LimitItemView, 0, len(rows)+1)
	hasGlobal := false
	for _, r := range rows {
		label := "个人账号全局上限"
		if r.AppId > 0 {
			if name, ok := appLabels[r.AppId]; ok {
				label = name
			} else {
				label = fmt.Sprintf("应用 #%d", r.AppId)
			}
		} else {
			hasGlobal = true
		}
		updated := ""
		if r.UpdatedAt != nil {
			updated = r.UpdatedAt.Format("Y-m-d H:i:s")
		}
		monthSnap := s.meter.GetMonthUsage(ctx, userID, r.AppId)
		if r.AppId > 0 {
			var appRec *entity.Apps
			if err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: r.AppId}).Scan(&appRec); err == nil && appRec != nil {
				monthSnap.DBCollections, monthSnap.DBIndexes = CountAppDBObjects(ctx, appRec)
			}
		} else {
			monthSnap.DBCollections, monthSnap.DBIndexes = CountUserDBObjects(ctx, userID)
		}
		out = append(out, LimitItemView{
			Id:                           r.Id,
			UserID:                       r.UserId,
			AppID:                        r.AppId,
			AppLabel:                     label,
			MaxDailyVCPUSec:              r.MaxDailyVcpuSec,
			MaxDailyGBs:                  r.MaxDailyGbs,
			MaxDailyInvocations:          r.MaxDailyInvocations,
			MaxDailyEgressMB:             r.MaxDailyEgressMb,
			MaxDailyRU:                   r.MaxDailyRu,
			MaxDailyWU:                   r.MaxDailyWu,
			MaxStorageMB:                 r.MaxStorageMb,
			MaxMonthlyVCPUSec:            r.MaxMonthlyVcpuSec,
			MaxMonthlyGBs:                r.MaxMonthlyGbs,
			MaxMonthlyInvocations:        r.MaxMonthlyInvocations,
			MaxMonthlyFnEgressMB:         r.MaxMonthlyFnEgressMb,
			MaxDBStorageMB:               r.MaxDbStorageMb,
			MaxDBCollections:             r.MaxDbCollections,
			MaxDBIndexes:                 r.MaxDbIndexes,
			MaxCloudStorageMB:            r.MaxCloudStorageMb,
			MaxMonthlyStorageDownloadOps: r.MaxMonthlyStorageDownloadOps,
			MaxMonthlyStorageUploadOps:   r.MaxMonthlyStorageUploadOps,
			MaxMonthlyStorageEgressMB:    r.MaxMonthlyStorageEgressMb,
			MaxStaticStorageMB:           r.MaxStaticStorageMb,
			MaxMonthlyStaticEgressMB:     r.MaxMonthlyStaticEgressMb,
			Enabled:                      r.Enabled,
			Today:                        s.meter.GetTodayUsage(ctx, userID, r.AppId),
			Month:                        monthSnap,
			UpdatedAt:                    updated,
		})
	}
	if !hasGlobal {
		globalMonth := s.meter.GetMonthUsage(ctx, userID, 0)
		globalMonth.DBCollections, globalMonth.DBIndexes = CountUserDBObjects(ctx, userID)
		globalRow := LimitItemView{
			UserID:   userID,
			AppID:    0,
			AppLabel: "个人账号全局上限",
			Enabled:  true,
			Today:    s.meter.GetTodayUsage(ctx, userID, 0),
			Month:    globalMonth,
		}
		out = append([]LimitItemView{globalRow}, out...)
	}
	return out, nil
}

// SaveLimit 保存或更新个人账号级（AppID=0）或指定应用级的每日资源上限。
func (s *Service) SaveLimit(ctx context.Context, userID int64, in SaveLimitInput) (*LimitItemView, error) {
	if in.AppID < 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "app_id 必须为非负整数")
	}
	if in.MaxDailyVCPUSec < 0 || in.MaxDailyGBs < 0 || in.MaxDailyInvocations < 0 || in.MaxDailyEgressMB < 0 ||
		in.MaxDailyRU < 0 || in.MaxDailyWU < 0 || in.MaxStorageMB < 0 ||
		in.MaxMonthlyVCPUSec < 0 || in.MaxMonthlyGBs < 0 || in.MaxMonthlyInvocations < 0 || in.MaxMonthlyFnEgressMB < 0 ||
		in.MaxDBStorageMB < 0 || in.MaxDBCollections < 0 || in.MaxDBIndexes < 0 ||
		in.MaxCloudStorageMB < 0 || in.MaxMonthlyStorageDownloadOps < 0 || in.MaxMonthlyStorageUploadOps < 0 ||
		in.MaxMonthlyStorageEgressMB < 0 || in.MaxStaticStorageMB < 0 || in.MaxMonthlyStaticEgressMB < 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "资源上限值不能为负数")
	}
	// 防刷资源上限不可超过平台最高套餐对应维度（0 表示沿用最高套餐默认上限）
	if err := ValidateLimitInputAgainstCeiling(in, s.GetHighestPlanCeiling(ctx)); err != nil {
		return nil, err
	}
	// 如果指定了具体应用，校验该应用归属于当前用户所拥有的工作空间
	if in.AppID > 0 {
		meta, err := s.meter.ResolveAppOwnerMeta(ctx, in.AppID)
		if err != nil || meta == nil {
			return nil, gerror.NewCode(gcode.CodeNotFound, "目标应用不存在")
		}
		if meta.OwnerUserID != userID {
			return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅应用所属工作空间所有者可设置计费资源上限")
		}
	}

	var existing *entity.BillingDailyLimits
	_ = dao.BillingDailyLimits.Ctx(ctx).Where(do.BillingDailyLimits{
		UserId: userID,
		AppId:  in.AppID,
	}).Scan(&existing)

	data := do.BillingDailyLimits{
		MaxDailyVcpuSec:              in.MaxDailyVCPUSec,
		MaxDailyGbs:                  in.MaxDailyGBs,
		MaxDailyInvocations:          in.MaxDailyInvocations,
		MaxDailyEgressMb:             in.MaxDailyEgressMB,
		MaxDailyRu:                   in.MaxDailyRU,
		MaxDailyWu:                   in.MaxDailyWU,
		MaxStorageMb:                 in.MaxStorageMB,
		MaxMonthlyVcpuSec:            in.MaxMonthlyVCPUSec,
		MaxMonthlyGbs:                in.MaxMonthlyGBs,
		MaxMonthlyInvocations:        in.MaxMonthlyInvocations,
		MaxMonthlyFnEgressMb:         in.MaxMonthlyFnEgressMB,
		MaxDbStorageMb:               in.MaxDBStorageMB,
		MaxDbCollections:             in.MaxDBCollections,
		MaxDbIndexes:                 in.MaxDBIndexes,
		MaxCloudStorageMb:            in.MaxCloudStorageMB,
		MaxMonthlyStorageDownloadOps: in.MaxMonthlyStorageDownloadOps,
		MaxMonthlyStorageUploadOps:   in.MaxMonthlyStorageUploadOps,
		MaxMonthlyStorageEgressMb:    in.MaxMonthlyStorageEgressMB,
		MaxStaticStorageMb:           in.MaxStaticStorageMB,
		MaxMonthlyStaticEgressMb:     in.MaxMonthlyStaticEgressMB,
		Enabled:                      in.Enabled,
	}
	if existing == nil {
		data.UserId = userID
		data.AppId = in.AppID
		if _, err := dao.BillingDailyLimits.Ctx(ctx).Data(data).Insert(); err != nil {
			return nil, gerror.Wrap(err, "创建每日资源上限失败")
		}
	} else {
		if _, err := dao.BillingDailyLimits.Ctx(ctx).Where(do.BillingDailyLimits{Id: existing.Id}).Data(data).Update(); err != nil {
			return nil, gerror.Wrap(err, "更新每日资源上限失败")
		}
	}

	s.meter.InvalidateUserCache(userID)
	audit.Record(ctx, "billing.limit.save", "billing_limit", fmt.Sprintf("u%d/app%d", userID, in.AppID), map[string]any{
		"max_monthly_gbs":                  in.MaxMonthlyGBs,
		"max_monthly_invocations":          in.MaxMonthlyInvocations,
		"max_monthly_fn_egress_mb":         in.MaxMonthlyFnEgressMB,
		"max_db_storage_mb":                in.MaxDBStorageMB,
		"max_daily_ru":                     in.MaxDailyRU,
		"max_daily_wu":                     in.MaxDailyWU,
		"max_db_collections":               in.MaxDBCollections,
		"max_db_indexes":                   in.MaxDBIndexes,
		"max_cloud_storage_mb":             in.MaxCloudStorageMB,
		"max_monthly_storage_download_ops": in.MaxMonthlyStorageDownloadOps,
		"max_monthly_storage_upload_ops":   in.MaxMonthlyStorageUploadOps,
		"max_monthly_storage_egress_mb":    in.MaxMonthlyStorageEgressMB,
		"max_static_storage_mb":            in.MaxStaticStorageMB,
		"max_monthly_static_egress_mb":     in.MaxMonthlyStaticEgressMB,
		"enabled":                          in.Enabled,
	})

	list, err := s.ListLimits(ctx, userID)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].AppID == in.AppID {
			return &list[i], nil
		}
	}
	return nil, nil
}

// AdminListAccounts 列出全部用户的计费账户概览（超管视图）。
func (s *Service) AdminListAccounts(ctx context.Context, keyword string) ([]AccountSummary, error) {
	var users []*entity.Users
	m := dao.Users.Ctx(ctx)
	if kw := strings.TrimSpace(keyword); kw != "" {
		like := "%" + kw + "%"
		cols := dao.Users.Columns()
		m = m.Where(m.Builder().WhereLike(cols.Username, like).WhereOrLike(cols.Email, like).WhereOrLike(cols.DisplayName, like))
	}
	if err := m.OrderAsc(dao.Users.Columns().Id).Scan(&users); err != nil {
		return nil, gerror.Wrap(err, "查询用户列表失败")
	}

	var accounts []*entity.UserBillingAccounts
	_ = dao.UserBillingAccounts.Ctx(ctx).Scan(&accounts)
	acctByUser := make(map[int64]*entity.UserBillingAccounts, len(accounts))
	for _, a := range accounts {
		acctByUser[a.UserId] = a
	}

	now := time.Now()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	var monthRows []*entity.BillingUsageHourly
	_ = dao.BillingUsageHourly.Ctx(ctx).WhereGTE(dao.BillingUsageHourly.Columns().HourBucket, monthStart).Scan(&monthRows)
	monthByUser := make(map[int64]int64)
	for _, r := range monthRows {
		monthByUser[r.UserId] += r.CostTotalMicro
	}

	cfg := CurrentConfig()
	out := make([]AccountSummary, 0, len(users))
	for _, u := range users {
		item := AccountSummary{
			UserID:              u.Id,
			Username:            u.Username,
			DisplayName:         u.DisplayName,
			Status:              AccountStatusActive,
			MonthConsumedMicro:  monthByUser[u.Id],
			CurrentHourEstMicro: s.estimateCurrentHourCostForUser(ctx, u.Id, cfg),
			EnforceMode:         cfg.EnforceMode,
			BillingEnabled:      cfg.Enabled,
		}
		if a := acctByUser[u.Id]; a != nil {
			item.BalanceMicro = a.BalanceMicro
			item.FreeCreditMicro = a.FreeCreditMicro
			item.CreditLimitMicro = a.CreditLimitMicro
			item.AvailableMicro = a.BalanceMicro + a.FreeCreditMicro + a.CreditLimitMicro
			item.TotalConsumedMicro = a.TotalConsumedMicro
			item.Status = a.Status
			if a.OverdueSince != nil {
				item.OverdueSince = a.OverdueSince.Format("Y-m-d H:i:s")
			}
		} else {
			item.FreeCreditMicro = cfg.InitialFreeCreditMicro
			item.AvailableMicro = cfg.InitialFreeCreditMicro
		}
		out = append(out, item)
	}
	return out, nil
}

// AdminAdjustAccount 由平台超管对指定个人计费账户执行调账、发体验金、调信用额或变更状态（全程事务强一致）。
func (s *Service) AdminAdjustAccount(ctx context.Context, targetUserID int64, in AdjustInput) (*AccountSummary, error) {
	if targetUserID <= 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "目标用户 ID 不合法")
	}
	var targetUser *entity.Users
	if err := dao.Users.Ctx(ctx).Where(do.Users{Id: targetUserID}).Scan(&targetUser); err != nil || targetUser == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标用户不存在")
	}

	entryType := strings.TrimSpace(in.EntryType)
	switch entryType {
	case LedgerTypeAdminAdjust, LedgerTypeGrantCredit, LedgerTypeCreditLimit:
	default:
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "不支持的调账类型，仅支持 admin_adjust / grant_credit / credit_limit")
	}
	if entryType == LedgerTypeCreditLimit && in.AmountMicro < 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "信用额度不能为负数")
	}
	if entryType != LedgerTypeCreditLimit && in.AmountMicro == 0 && strings.TrimSpace(in.Status) == "" {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "调账金额不能为 0")
	}
	remark := strings.TrimSpace(in.Remark)
	if remark == "" {
		remark = "平台管理员人工调账"
	}

	if _, err := s.EnsureAccount(ctx, targetUserID); err != nil {
		return nil, err
	}

	refKey := fmt.Sprintf("adjust:%s:u%d:%d", entryType, targetUserID, time.Now().UnixNano())
	err := dao.UserBillingAccounts.Transaction(ctx, func(ctx context.Context, tx gdb.TX) error {
		var acct *entity.UserBillingAccounts
		if err := dao.UserBillingAccounts.Ctx(ctx).TX(tx).
			Where(do.UserBillingAccounts{UserId: targetUserID}).
			LockUpdate().
			Scan(&acct); err != nil || acct == nil {
			return gerror.New("锁定个人计费账户失败")
		}

		newBalance := acct.BalanceMicro
		newFree := acct.FreeCreditMicro
		newCredit := acct.CreditLimitMicro
		newStatus := acct.Status
		var amtDelta, freeDelta int64

		switch entryType {
		case LedgerTypeAdminAdjust:
			newBalance += in.AmountMicro
			amtDelta = in.AmountMicro
		case LedgerTypeGrantCredit:
			newFree += in.AmountMicro
			if newFree < 0 {
				return gerror.NewCode(gcode.CodeValidationFailed, "扣减后体验金不能为负数")
			}
			freeDelta = in.AmountMicro
		case LedgerTypeCreditLimit:
			newCredit = in.AmountMicro
		}

		if st := strings.TrimSpace(in.Status); st != "" {
			if st != AccountStatusActive && st != AccountStatusFrozen {
				return gerror.NewCode(gcode.CodeValidationFailed, "人工状态仅支持 active 或 frozen")
			}
			newStatus = st
		}

		// 若此前欠费，调账后可用额度恢复大于 0 则自动恢复为正常状态
		clearOverdueSince := false
		updateData := do.UserBillingAccounts{
			BalanceMicro:     newBalance,
			FreeCreditMicro:  newFree,
			CreditLimitMicro: newCredit,
			Status:           newStatus,
		}
		if newStatus == AccountStatusOverdue && newBalance+newFree+newCredit > 0 {
			updateData.Status = AccountStatusActive
			clearOverdueSince = true
		} else if updateData.Status == AccountStatusActive && acct.OverdueSince != nil {
			clearOverdueSince = true
		} else if updateData.Status == AccountStatusOverdue && acct.OverdueSince == nil {
			updateData.OverdueSince = gtime.Now()
		}

		if _, err := dao.UserBillingAccounts.Ctx(ctx).TX(tx).
			Where(do.UserBillingAccounts{Id: acct.Id}).
			Data(updateData).
			Update(); err != nil {
			return err
		}
		if clearOverdueSince {
			if _, err := dao.UserBillingAccounts.Ctx(ctx).TX(tx).
				Where(do.UserBillingAccounts{Id: acct.Id}).
				Data(dao.UserBillingAccounts.Columns().OverdueSince, gdb.Raw("NULL")).
				Update(); err != nil {
				return err
			}
		}

		_, err := dao.BillingLedger.Ctx(ctx).TX(tx).Data(do.BillingLedger{
			UserId:               targetUserID,
			EntryType:            entryType,
			AmountMicro:          amtDelta,
			FreeCreditDeltaMicro: freeDelta,
			BalanceAfterMicro:    newBalance,
			FreeCreditAfterMicro: newFree,
			RefKey:               refKey,
			OperatorUserId:       in.OperatorUserID,
			Remark:               remark,
		}).Insert()
		return err
	})
	if err != nil {
		return nil, gerror.Wrap(err, "执行个人计费账户调账失败")
	}

	s.meter.InvalidateUserCache(targetUserID)
	// 账户调账/解冻/冻结后立即同步该用户名下所有独立 PG 角色的登录状态（秒级解锁或封号）
	s.SyncUserPGRoleLogins(ctx, targetUserID)
	audit.Record(ctx, "billing.account.adjust", "billing_account", fmt.Sprintf("u%d(%s)", targetUserID, targetUser.Username), map[string]any{
		"entry_type":   entryType,
		"amount_micro": in.AmountMicro,
		"status":       in.Status,
		"remark":       remark,
	})
	return s.GetAccountSummary(ctx, targetUserID)
}

func (s *Service) loadOwnedAppLabels(ctx context.Context, userID int64) map[int64]string {
	out := make(map[int64]string)
	var wsList []*entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{OwnerUserId: userID}).Scan(&wsList); err != nil || len(wsList) == 0 {
		return out
	}
	wsMap := make(map[int64]string, len(wsList))
	wsIDs := make([]int64, 0, len(wsList))
	for _, ws := range wsList {
		wsMap[ws.Id] = ws.Slug
		wsIDs = append(wsIDs, ws.Id)
	}
	var apps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).WhereIn(dao.Apps.Columns().WorkspaceId, wsIDs).Scan(&apps); err != nil {
		return out
	}
	for _, a := range apps {
		out[a.Id] = fmt.Sprintf("%s/%s", wsMap[a.WorkspaceId], a.Slug)
	}
	return out
}
