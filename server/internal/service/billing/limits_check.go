package billing

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/alert"
	"github.com/ayflying/fndeck/server/internal/service/pgschema"
)

// MonthUsageSnapshot 返回当前自然月累计用量及分域实时容量（用于月度限额校验与管理台展示）。
type MonthUsageSnapshot struct {
	FnInvocations      int64   `json:"fn_invocations"`
	FnGBs              float64 `json:"fn_gbs"`
	FnEgressBytes      int64   `json:"fn_egress_bytes"`
	StorageUploadOps   int64   `json:"storage_upload_ops"`
	StorageDownloadOps int64   `json:"storage_download_ops"`
	StorageEgressBytes int64   `json:"storage_egress_bytes"`
	StaticRequests     int64   `json:"static_requests"`
	StaticEgressBytes  int64   `json:"static_egress_bytes"`
	DBStorageBytes     int64   `json:"db_storage_bytes"`
	StorageBytes       int64   `json:"storage_bytes"`
	StaticBytes        int64   `json:"static_bytes"`
	DBCollections      int     `json:"db_collections"`
	DBIndexes          int     `json:"db_indexes"`
}

type cachedMonthBase struct {
	snap               MonthUsageSnapshot
	currentHourSettled bool
	hourKey            string
	expiresAt          time.Time
}

// GetMonthUsage 汇总指定个人账号（appID=0）或单应用当前自然月累计用量（已结算小时 30 秒短期缓存 + 当前未结算小时实时增量 + 分域实时容量）。
func (m *Meter) GetMonthUsage(ctx context.Context, userID, appID int64) MonthUsageSnapshot {
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now()
	curHour := now.Truncate(time.Hour)
	curHourKey := formatHourKey(curHour)

	base, curSettled := m.getCachedSettledMonthBase(ctx, userID, appID, now, curHour, curHourKey)
	if !curSettled {
		for _, item := range m.SnapshotHourUsages(ctx, curHour) {
			if appID > 0 {
				if item.AppID != appID {
					continue
				}
			} else if item.UserID != userID {
				continue
			}
			base.FnInvocations += item.FnInvocations
			base.FnGBs += item.FnGBs
			base.FnEgressBytes += item.FnEgressBytes
			base.StorageUploadOps += item.StorageUploadOps
			base.StorageDownloadOps += item.StorageDownloadOps
			base.StorageEgressBytes += item.StorageEgressBytes
			base.StaticRequests += item.StaticRequests
			base.StaticEgressBytes += item.StaticEgressBytes
		}
	}

	if appID > 0 {
		capSnap := m.GetAppCapacity(appID)
		base.DBStorageBytes = capSnap.DBBytes
		base.StorageBytes = capSnap.StorageBytes
		base.StaticBytes = capSnap.StaticBytes
	} else if userID > 0 {
		capSnap := m.sumUserCapacity(ctx, userID)
		base.DBStorageBytes = capSnap.DBBytes
		base.StorageBytes = capSnap.StorageBytes
		base.StaticBytes = capSnap.StaticBytes
	}
	return base
}

func (m *Meter) getCachedSettledMonthBase(ctx context.Context, userID, appID int64, now, curHour time.Time, curHourKey string) (MonthUsageSnapshot, bool) {
	monthKey := now.Format("2006-01")
	cacheKey := fmt.Sprintf("%s:%d:%d", monthKey, userID, appID)

	m.cacheMu.RLock()
	if hit, ok := m.monthBaseCache[cacheKey]; ok && hit.hourKey == curHourKey && now.Before(hit.expiresAt) {
		m.cacheMu.RUnlock()
		return hit.snap, hit.currentHourSettled
	}
	m.cacheMu.RUnlock()

	var (
		snap       MonthUsageSnapshot
		curSettled bool
	)
	periodStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	periodEnd := periodStart.AddDate(0, 1, 0)
	curHourUTC := curHour.UTC()

	// 在无数据库单测环境中安全降级为空历史基数，仅统计内存当前小时实时增量
	func() {
		defer func() { _ = recover() }()
		cols := dao.BillingUsageHourly.Columns()
		model := dao.BillingUsageHourly.Ctx(ctx).
			WhereGTE(cols.HourBucket, periodStart).
			WhereLT(cols.HourBucket, periodEnd)
		if appID > 0 {
			model = model.Where(do.BillingUsageHourly{AppId: appID})
		} else {
			model = model.Where(do.BillingUsageHourly{UserId: userID})
		}
		var rows []*entity.BillingUsageHourly
		if err := model.Scan(&rows); err != nil {
			return
		}
		for _, r := range rows {
			snap.FnInvocations += r.FnInvocations
			snap.FnGBs += r.FnGbs
			snap.FnEgressBytes += r.FnEgressBytes
			snap.StorageUploadOps += r.StorageUploadOps
			snap.StorageDownloadOps += r.StorageDownloadOps
			snap.StorageEgressBytes += r.StorageEgressBytes
			snap.StaticRequests += r.StaticRequests
			snap.StaticEgressBytes += r.StaticEgressBytes
			if r.HourBucket != nil && r.HourBucket.Time.UTC().Truncate(time.Hour).Equal(curHourUTC) {
				curSettled = true
			}
		}
	}()

	m.cacheMu.Lock()
	if m.monthBaseCache == nil {
		m.monthBaseCache = make(map[string]*cachedMonthBase)
	}
	m.monthBaseCache[cacheKey] = &cachedMonthBase{
		snap:               snap,
		currentHourSettled: curSettled,
		hourKey:            curHourKey,
		expiresAt:          now.Add(30 * time.Second),
	}
	m.cacheMu.Unlock()
	return snap, curSettled
}

func (m *Meter) sumUserCapacity(ctx context.Context, userID int64) AppCapacitySnapshot {
	var total AppCapacitySnapshot
	defer func() { _ = recover() }()
	var wsList []*entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{OwnerUserId: userID}).Scan(&wsList); err != nil || len(wsList) == 0 {
		return total
	}
	wsIDs := make([]int64, 0, len(wsList))
	for _, ws := range wsList {
		wsIDs = append(wsIDs, ws.Id)
	}
	var apps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).WhereIn(dao.Apps.Columns().WorkspaceId, wsIDs).Scan(&apps); err != nil {
		return total
	}
	m.cacheMu.RLock()
	for _, a := range apps {
		if c, ok := m.capacityCache[a.Id]; ok {
			total.DBBytes += c.DBBytes
			total.StorageBytes += c.StorageBytes
			total.StaticBytes += c.StaticBytes
		} else {
			total.DBBytes += m.storageCache[a.Id]
		}
	}
	m.cacheMu.RUnlock()
	return total
}

// CheckFullRule 纯函数版本，便于单元测试直接验证四大类十四项上限规则（含月度、每日与分域容量）。
func CheckFullRule(rule *entity.BillingDailyLimits, today TodayUsageSnapshot, month MonthUsageSnapshot, kind string) *BlockReason {
	return checkRuleFull(rule, today, month, kind, "测试", 0)
}

// CheckCapacityIncoming 在写入云存储文件或发布静态站点前，连同本次待写入字节一起校验是否超限，避免单次大文件穿透配额。
func (m *Meter) CheckCapacityIncoming(ctx context.Context, ownerUserID, appID int64, kind string, incomingBytes int64) *BlockReason {
	cfg := CurrentConfig()
	if !cfg.Enabled || ownerUserID <= 0 {
		return nil
	}
	if reason := m.checkAccountEnforce(ctx, cfg, ownerUserID); reason != nil {
		return reason
	}
	if incomingBytes < 0 {
		incomingBytes = 0
	}
	if reason := m.checkActiveSubscriptionOverage(ctx, ownerUserID, appID, kind, incomingBytes); reason != nil {
		m.dispatchLimitAlert(ownerUserID, appID, reason)
		return reason
	}
	ceiling := m.GetHighestPlanCeiling(ctx)
	if appID > 0 {
		customAppRule := m.getCachedDailyLimit(ctx, ownerUserID, appID)
		effAppRule := MergeLimitRuleWithCeiling(customAppRule, ceiling.Quota)
		scopeLabel := "应用"
		if customAppRule == nil || !customAppRule.Enabled {
			scopeLabel = defaultCeilingScopeLabel(ceiling)
		}
		today := m.GetTodayUsage(ctx, ownerUserID, appID)
		month := m.GetMonthUsage(ctx, ownerUserID, appID)
		if reason := checkRuleFull(effAppRule, today, month, kind, scopeLabel, incomingBytes); reason != nil {
			m.dispatchLimitAlert(ownerUserID, appID, reason)
			return reason
		}
	}
	if rule := m.getCachedDailyLimit(ctx, ownerUserID, 0); rule != nil && rule.Enabled {
		today := m.GetTodayUsage(ctx, ownerUserID, 0)
		month := m.GetMonthUsage(ctx, ownerUserID, 0)
		if reason := checkRuleFull(rule, today, month, kind, "个人账号", incomingBytes); reason != nil {
			m.dispatchLimitAlert(ownerUserID, 0, reason)
			return reason
		}
	}
	return nil
}

// CheckDBObjectLimit 在创建新集合、CREATE TABLE 或 CREATE INDEX 前实时校验集合/表数量与索引数量上限。
func (m *Meter) CheckDBObjectLimit(ctx context.Context, ownerUserID, appID int64, addingCollection, addingIndex bool) *BlockReason {
	cfg := CurrentConfig()
	if !cfg.Enabled || ownerUserID <= 0 || (!addingCollection && !addingIndex) {
		return nil
	}
	var appRule, globalRule *entity.BillingDailyLimits
	ceiling := m.GetHighestPlanCeiling(ctx)
	if appID > 0 {
		appRule = MergeLimitRuleWithCeiling(m.getCachedDailyLimit(ctx, ownerUserID, appID), ceiling.Quota)
	}
	globalRule = m.getCachedDailyLimit(ctx, ownerUserID, 0)

	needAppCol := addingCollection && appRule != nil && appRule.Enabled && appRule.MaxDbCollections > 0
	needAppIdx := addingIndex && appRule != nil && appRule.Enabled && appRule.MaxDbIndexes > 0
	needUserCol := addingCollection && globalRule != nil && globalRule.Enabled && globalRule.MaxDbCollections > 0
	needUserIdx := addingIndex && globalRule != nil && globalRule.Enabled && globalRule.MaxDbIndexes > 0

	var (
		sub      *entity.AppSubscriptions
		subQuota PlanQuota
	)
	if appID > 0 {
		sub, subQuota = m.getCachedActiveAppSub(ctx, appID)
	}
	needSubCol := addingCollection && sub != nil && !sub.OveragePayg && subQuota.QuotaDBCollections > 0
	needSubIdx := addingIndex && sub != nil && !sub.OveragePayg && subQuota.QuotaDBIndexes > 0
	if !needAppCol && !needAppIdx && !needUserCol && !needUserIdx && !needSubCol && !needSubIdx {
		return nil
	}

	if needAppCol || needAppIdx || needSubCol || needSubIdx {
		var appRec *entity.Apps
		if err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Scan(&appRec); err == nil && appRec != nil {
			colCnt, idxCnt := CountAppDBObjects(ctx, appRec)
			if needSubCol && colCnt >= subQuota.QuotaDBCollections {
				reason := &BlockReason{
					HTTPStatus: http.StatusTooManyRequests,
					Code:       "PLAN_QUOTA_EXCEEDED:db_collections",
					Message:    fmt.Sprintf("该应用已达到当前套餐「%s」云数据库集合/数据表数量上限（%d 个），请开启「超额转按量」或升级套餐", sub.PlanName, subQuota.QuotaDBCollections),
				}
				m.dispatchLimitAlert(ownerUserID, appID, reason)
				return reason
			}
			if needSubIdx && idxCnt >= subQuota.QuotaDBIndexes {
				reason := &BlockReason{
					HTTPStatus: http.StatusTooManyRequests,
					Code:       "PLAN_QUOTA_EXCEEDED:db_indexes",
					Message:    fmt.Sprintf("该应用已达到当前套餐「%s」云数据库索引数量上限（%d 个），请开启「超额转按量」或升级套餐", sub.PlanName, subQuota.QuotaDBIndexes),
				}
				m.dispatchLimitAlert(ownerUserID, appID, reason)
				return reason
			}
			if needAppCol && colCnt >= appRule.MaxDbCollections {
				reason := &BlockReason{
					HTTPStatus: http.StatusTooManyRequests,
					Code:       "DB_OBJECT_LIMIT_EXCEEDED:collections",
					Message:    fmt.Sprintf("已达到应用云数据库集合/数据表数量上限（%d 个），请清理无用集合/表或调高上限", appRule.MaxDbCollections),
				}
				m.dispatchLimitAlert(ownerUserID, appID, reason)
				return reason
			}
			if needAppIdx && idxCnt >= appRule.MaxDbIndexes {
				reason := &BlockReason{
					HTTPStatus: http.StatusTooManyRequests,
					Code:       "DB_OBJECT_LIMIT_EXCEEDED:indexes",
					Message:    fmt.Sprintf("已达到应用云数据库索引数量上限（%d 个），请清理无用索引或调高上限", appRule.MaxDbIndexes),
				}
				m.dispatchLimitAlert(ownerUserID, appID, reason)
				return reason
			}
		}
	}

	if needUserCol || needUserIdx {
		colCnt, idxCnt := CountUserDBObjects(ctx, ownerUserID)
		if needUserCol && colCnt >= globalRule.MaxDbCollections {
			reason := &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "DB_OBJECT_LIMIT_EXCEEDED:collections",
				Message:    fmt.Sprintf("已达到个人账号云数据库集合/数据表数量上限（%d 个），请清理无用集合/表或调高上限", globalRule.MaxDbCollections),
			}
			m.dispatchLimitAlert(ownerUserID, 0, reason)
			return reason
		}
		if needUserIdx && idxCnt >= globalRule.MaxDbIndexes {
			reason := &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "DB_OBJECT_LIMIT_EXCEEDED:indexes",
				Message:    fmt.Sprintf("已达到个人账号云数据库索引数量上限（%d 个），请清理无用索引或调高上限", globalRule.MaxDbIndexes),
			}
			m.dispatchLimitAlert(ownerUserID, 0, reason)
			return reason
		}
	}
	return nil
}

// CountAppDBObjects 统计单个应用的轻量集合数 + 独立 PG Schema 表数量与索引数量。
func CountAppDBObjects(ctx context.Context, appRec *entity.Apps) (collections int, indexes int) {
	if appRec == nil || appRec.Id <= 0 {
		return 0, 0
	}
	defer func() { _ = recover() }()
	var row struct {
		Cnt int `json:"cnt"`
	}
	if err := g.DB().Ctx(ctx).Raw(
		"SELECT COUNT(DISTINCT collection_name) AS cnt FROM app_collection_items WHERE app_id = ?",
		appRec.Id,
	).Scan(&row); err == nil && row.Cnt > 0 {
		collections += row.Cnt
	}

	if appRec.EnablePostgres && strings.TrimSpace(appRec.PgSchemaName) != "" {
		if execDB, _, err := pgschema.ResolveExecPoolWithNodeID(ctx, appRec.PgNodeId, appRec.PgDsnCipher, true); err == nil && execDB != nil {
			var tblCnt, idxCnt int
			if qErr := execDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM pg_tables WHERE schemaname = $1", appRec.PgSchemaName).Scan(&tblCnt); qErr == nil && tblCnt > 0 {
				collections += tblCnt
			}
			if qErr := execDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM pg_indexes WHERE schemaname = $1", appRec.PgSchemaName).Scan(&idxCnt); qErr == nil && idxCnt > 0 {
				indexes += idxCnt
			}
		}
	}
	return collections, indexes
}

// CountUserDBObjects 汇总个人账号下全部应用的集合/数据表数量与索引数量。
func CountUserDBObjects(ctx context.Context, userID int64) (collections int, indexes int) {
	if userID <= 0 {
		return 0, 0
	}
	defer func() { _ = recover() }()
	var wsList []*entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{OwnerUserId: userID}).Scan(&wsList); err != nil || len(wsList) == 0 {
		return 0, 0
	}
	wsIDs := make([]int64, 0, len(wsList))
	for _, ws := range wsList {
		wsIDs = append(wsIDs, ws.Id)
	}
	var apps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).WhereIn(dao.Apps.Columns().WorkspaceId, wsIDs).Scan(&apps); err != nil {
		return 0, 0
	}
	for _, a := range apps {
		c, i := CountAppDBObjects(ctx, a)
		collections += c
		indexes += i
	}
	return collections, indexes
}

func (m *Meter) checkAccountEnforce(ctx context.Context, cfg Config, ownerUserID int64) *BlockReason {
	if cfg.EnforceMode != EnforceModeEnforce {
		return nil
	}
	st := m.getCachedAccountState(ctx, ownerUserID)
	if st == nil {
		return nil
	}
	if st.status == AccountStatusFrozen {
		return &BlockReason{
			HTTPStatus: http.StatusPaymentRequired,
			Code:       "ACCOUNT_FROZEN",
			Message:    "该应用所属计费账户已被冻结，请联系平台管理员处理",
		}
	}
	if st.status == AccountStatusOverdue || st.available <= 0 {
		return &BlockReason{
			HTTPStatus: http.StatusPaymentRequired,
			Code:       "ACCOUNT_OVERDUE",
			Message:    "该应用所属计费账户余额不足，服务已暂停，请补充额度后恢复",
		}
	}
	return nil
}

func (m *Meter) dispatchLimitAlert(ownerUserID, appID int64, reason *BlockReason) {
	if appID > 0 {
		alert.DispatchAsync(alert.EventPayload{
			UserID:     ownerUserID,
			EventType:  alert.EventBillingLimitExceeded,
			Severity:   alert.SeverityWarning,
			Title:      fmt.Sprintf("应用 #%d 触发防刷资源上限", appID),
			Content:    reason.Message,
			ResourceID: fmt.Sprintf("app:%d:%s", appID, reason.Code),
		})
		return
	}
	alert.DispatchAsync(alert.EventPayload{
		UserID:     ownerUserID,
		EventType:  alert.EventBillingLimitExceeded,
		Severity:   alert.SeverityWarning,
		Title:      "个人账号触发全局防刷资源上限",
		Content:    reason.Message,
		ResourceID: fmt.Sprintf("user:%d:%s", ownerUserID, reason.Code),
	})
}

func checkRuleFull(rule *entity.BillingDailyLimits, today TodayUsageSnapshot, month MonthUsageSnapshot, kind, scopeLabel string, incomingBytes int64) *BlockReason {
	if rule == nil || !rule.Enabled {
		return nil
	}
	const mb = int64(1024 * 1024)

	switch kind {
	case CheckKindFunction:
		// 1. 新版按月上限（云函数）
		if rule.MaxMonthlyInvocations > 0 && month.FnInvocations >= rule.MaxMonthlyInvocations {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "MONTHLY_LIMIT_EXCEEDED:fn_invocations",
				Message:    fmt.Sprintf("已达到%s本月云函数调用次数上限（%d 次），下月 1 日零点自动重置", scopeLabel, rule.MaxMonthlyInvocations),
			}
		}
		if rule.MaxMonthlyGbs > 0 && month.FnGBs >= rule.MaxMonthlyGbs {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "MONTHLY_LIMIT_EXCEEDED:fn_gbs",
				Message:    fmt.Sprintf("已达到%s本月云函数资源使用量上限（%.2f GBs），下月 1 日零点自动重置", scopeLabel, rule.MaxMonthlyGbs),
			}
		}
		if rule.MaxMonthlyFnEgressMb > 0 && month.FnEgressBytes >= rule.MaxMonthlyFnEgressMb*mb {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "MONTHLY_LIMIT_EXCEEDED:fn_egress",
				Message:    fmt.Sprintf("已达到%s本月云函数出网流量上限（%d MB），下月 1 日零点自动重置", scopeLabel, rule.MaxMonthlyFnEgressMb),
			}
		}
		// 2. 兼容旧版每日防刷上限（若仍有配置）
		if rule.MaxDailyInvocations > 0 && today.FnInvocations >= rule.MaxDailyInvocations {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "DAILY_LIMIT_EXCEEDED:fn_invocations",
				Message:    fmt.Sprintf("已达到%s今日云函数调用次数上限（%d 次），次日零点自动重置", scopeLabel, rule.MaxDailyInvocations),
			}
		}
		if rule.MaxDailyGbs > 0 && today.FnGBs >= rule.MaxDailyGbs {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "DAILY_LIMIT_EXCEEDED:fn_gbs",
				Message:    fmt.Sprintf("已达到%s今日云函数资源使用量上限（%.2f GBs），次日零点自动重置", scopeLabel, rule.MaxDailyGbs),
			}
		}
		totalTodayEgress := today.FnEgressBytes + today.StorageEgressBytes + today.StaticEgressBytes
		if rule.MaxDailyEgressMb > 0 && totalTodayEgress >= rule.MaxDailyEgressMb*mb {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "DAILY_LIMIT_EXCEEDED:fn_egress",
				Message:    fmt.Sprintf("已达到%s今日出网流量上限（%d MB），次日零点自动重置", scopeLabel, rule.MaxDailyEgressMb),
			}
		}

	case CheckKindDataRead:
		if rule.MaxDailyRu > 0 && today.DBRU >= rule.MaxDailyRu {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "DAILY_LIMIT_EXCEEDED:db_ru",
				Message:    fmt.Sprintf("已达到%s今日云数据库读操作上限（%d RU），次日零点自动重置", scopeLabel, rule.MaxDailyRu),
			}
		}

	case CheckKindDataWrite:
		if rule.MaxDailyWu > 0 && today.DBWU >= rule.MaxDailyWu {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "DAILY_LIMIT_EXCEEDED:db_wu",
				Message:    fmt.Sprintf("已达到%s今日云数据库写操作上限（%d WU），次日零点自动重置", scopeLabel, rule.MaxDailyWu),
			}
		}
		if rule.MaxDbStorageMb > 0 && month.DBStorageBytes+incomingBytes >= rule.MaxDbStorageMb*mb {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "STORAGE_LIMIT_EXCEEDED:db_storage",
				Message:    fmt.Sprintf("已达到%s云数据库容量上限（%d MB），清理数据释放空间后自动恢复", scopeLabel, rule.MaxDbStorageMb),
			}
		}
		if rule.MaxStorageMb > 0 && today.DBStorageBytes+incomingBytes >= rule.MaxStorageMb*mb {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "STORAGE_LIMIT_EXCEEDED:db_storage",
				Message:    fmt.Sprintf("已达到%s数据层累计存储容量上限（%d MB），清理数据释放空间后自动恢复", scopeLabel, rule.MaxStorageMb),
			}
		}

	case CheckKindStorageUpload:
		if rule.MaxMonthlyStorageUploadOps > 0 && month.StorageUploadOps >= rule.MaxMonthlyStorageUploadOps {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "MONTHLY_LIMIT_EXCEEDED:storage_upload_ops",
				Message:    fmt.Sprintf("已达到%s本月云存储上传操作次数上限（%d 次），下月 1 日零点自动重置", scopeLabel, rule.MaxMonthlyStorageUploadOps),
			}
		}
		if rule.MaxCloudStorageMb > 0 && month.StorageBytes+incomingBytes > rule.MaxCloudStorageMb*mb {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "STORAGE_LIMIT_EXCEEDED:cloud_storage",
				Message:    fmt.Sprintf("写入后将超出%s云存储容量上限（%d MB），请清理旧文件或调高上限", scopeLabel, rule.MaxCloudStorageMb),
			}
		}
		if rule.MaxStorageMb > 0 && today.DBStorageBytes+incomingBytes > rule.MaxStorageMb*mb {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "STORAGE_LIMIT_EXCEEDED:total_storage",
				Message:    fmt.Sprintf("写入后将超出%s累计存储容量上限（%d MB），请清理旧数据后重试", scopeLabel, rule.MaxStorageMb),
			}
		}

	case CheckKindStorageDownload:
		if rule.MaxMonthlyStorageDownloadOps > 0 && month.StorageDownloadOps >= rule.MaxMonthlyStorageDownloadOps {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "MONTHLY_LIMIT_EXCEEDED:storage_download_ops",
				Message:    fmt.Sprintf("已达到%s本月云存储下载操作次数上限（%d 次），下月 1 日零点自动重置", scopeLabel, rule.MaxMonthlyStorageDownloadOps),
			}
		}
		if rule.MaxMonthlyStorageEgressMb > 0 && month.StorageEgressBytes >= rule.MaxMonthlyStorageEgressMb*mb {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "MONTHLY_LIMIT_EXCEEDED:storage_egress",
				Message:    fmt.Sprintf("已达到%s本月云存储出网流量上限（%d MB），下月 1 日零点自动重置", scopeLabel, rule.MaxMonthlyStorageEgressMb),
			}
		}
		totalTodayEgress := today.FnEgressBytes + today.StorageEgressBytes + today.StaticEgressBytes
		if rule.MaxDailyEgressMb > 0 && totalTodayEgress >= rule.MaxDailyEgressMb*mb {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "DAILY_LIMIT_EXCEEDED:fn_egress",
				Message:    fmt.Sprintf("已达到%s今日出网流量上限（%d MB），次日零点自动重置", scopeLabel, rule.MaxDailyEgressMb),
			}
		}

	case CheckKindStaticRead:
		if rule.MaxMonthlyStaticEgressMb > 0 && month.StaticEgressBytes >= rule.MaxMonthlyStaticEgressMb*mb {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "MONTHLY_LIMIT_EXCEEDED:static_egress",
				Message:    fmt.Sprintf("已达到%s本月前端网页托管出网流量上限（%d MB），下月 1 日零点自动重置", scopeLabel, rule.MaxMonthlyStaticEgressMb),
			}
		}
		totalTodayEgress := today.FnEgressBytes + today.StorageEgressBytes + today.StaticEgressBytes
		if rule.MaxDailyEgressMb > 0 && totalTodayEgress >= rule.MaxDailyEgressMb*mb {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "DAILY_LIMIT_EXCEEDED:fn_egress",
				Message:    fmt.Sprintf("已达到%s今日出网流量上限（%d MB），次日零点自动重置", scopeLabel, rule.MaxDailyEgressMb),
			}
		}

	case CheckKindStaticWrite:
		if rule.MaxStaticStorageMb > 0 && incomingBytes > rule.MaxStaticStorageMb*mb {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "STORAGE_LIMIT_EXCEEDED:static_storage",
				Message:    fmt.Sprintf("本次静态站点体积将超出%s前端网页托管容量上限（%d MB），请精简构建产物或调高上限", scopeLabel, rule.MaxStaticStorageMb),
			}
		}
		if rule.MaxStorageMb > 0 && today.DBStorageBytes+incomingBytes > rule.MaxStorageMb*mb {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "STORAGE_LIMIT_EXCEEDED:total_storage",
				Message:    fmt.Sprintf("发布后将超出%s累计存储容量上限（%d MB），请清理旧数据后重试", scopeLabel, rule.MaxStorageMb),
			}
		}
	}
	return nil
}
