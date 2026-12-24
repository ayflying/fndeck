package billing

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

// UsageSeriesPoint 表示按小时/天/月聚合后的趋势数据点。
type UsageSeriesPoint struct {
	Bucket         string  `json:"bucket"`
	FnInvocations  int64   `json:"fn_invocations"`
	FnVCPUSec      float64 `json:"fn_vcpu_sec"`
	FnIdleVCPUSec  float64 `json:"fn_idle_vcpu_sec"`
	FnGBs          float64 `json:"fn_gbs"`
	FnIdleGBs      float64 `json:"fn_idle_gbs"`
	FnEgressBytes  int64   `json:"fn_egress_bytes"`
	DBStorageBytes int64   `json:"db_storage_bytes"`
	DBRU           int64   `json:"db_ru"`
	DBWU           int64   `json:"db_wu"`
	CostFnMicro    int64   `json:"cost_fn_micro"`
	CostDBMicro    int64   `json:"cost_db_micro"`
	CostTotalMicro int64   `json:"cost_total_micro"`
}

// UsageAppBreakdown 表示时间窗内按单个应用拆解的消费与用量明细。
type UsageAppBreakdown struct {
	AppID          int64   `json:"app_id"`
	AppLabel       string  `json:"app_label"`
	FnInvocations  int64   `json:"fn_invocations"`
	FnVCPUSec      float64 `json:"fn_vcpu_sec"`
	FnIdleVCPUSec  float64 `json:"fn_idle_vcpu_sec"`
	FnGBs          float64 `json:"fn_gbs"`
	FnIdleGBs      float64 `json:"fn_idle_gbs"`
	FnEgressBytes  int64   `json:"fn_egress_bytes"`
	DBStorageBytes int64   `json:"db_storage_bytes"`
	DBRU           int64   `json:"db_ru"`
	DBWU           int64   `json:"db_wu"`
	CostFnMicro    int64   `json:"cost_fn_micro"`
	CostDBMicro    int64   `json:"cost_db_micro"`
	CostTotalMicro int64   `json:"cost_total_micro"`
}

// UsageReport 表示账单趋势与按应用明细的完整响应结构。
type UsageReport struct {
	Granularity      string              `json:"granularity"`
	StartDate        string              `json:"start_date"`
	EndDate          string              `json:"end_date"`
	TotalCostMicro   int64               `json:"total_cost_micro"`
	CostFnMicro      int64               `json:"cost_fn_micro"`
	CostDBMicro      int64               `json:"cost_db_micro"`
	TotalInvoc       int64               `json:"total_invocations"`
	TotalVCPUSec     float64             `json:"total_vcpu_sec"`
	TotalIdleVCPUSec float64             `json:"total_idle_vcpu_sec"`
	TotalGBs         float64             `json:"total_gbs"`
	TotalIdleGBs     float64             `json:"total_idle_gbs"`
	TotalEgress    int64               `json:"total_egress_bytes"`
	TotalRU        int64               `json:"total_ru"`
	TotalWU        int64               `json:"total_wu"`
	Series         []UsageSeriesPoint  `json:"series"`
	Apps           []UsageAppBreakdown `json:"apps"`
}

// TopUserCost 表示超管总览中的高消费用户排行项。
type TopUserCost struct {
	UserID         int64  `json:"user_id"`
	Username       string `json:"username"`
	CostTotalMicro int64  `json:"cost_total_micro"`
	FnInvocations  int64  `json:"fn_invocations"`
}

// AdminOverviewReport 表示全平台计费与营收总览。
type AdminOverviewReport struct {
	Days                 int                 `json:"days"`
	TotalCostMicro       int64               `json:"total_cost_micro"`
	CostFnMicro          int64               `json:"cost_fn_micro"`
	CostDBMicro          int64               `json:"cost_db_micro"`
	TotalInvocations     int64               `json:"total_invocations"`
	ActiveAccountCount   int                 `json:"active_account_count"`
	OverdueAccountCount  int                 `json:"overdue_account_count"`
	DailySeries          []UsageSeriesPoint  `json:"daily_series"`
	TopUsers             []TopUserCost       `json:"top_users"`
	TopApps              []UsageAppBreakdown `json:"top_apps"`
}

// QueryUserUsage 查询指定个人账号在给定时间范围内的用量趋势（hour/day/month）与分应用明细。
func (s *Service) QueryUserUsage(ctx context.Context, userID int64, granularity string, days int) (*UsageReport, error) {
	gran := normalizeGranularity(granularity)
	if days <= 0 {
		switch gran {
		case "hour":
			days = 2
		case "month":
			days = 180
		default:
			days = 30
		}
	}
	if days > 365 {
		days = 365
	}

	now := time.Now()
	start := now.AddDate(0, 0, -days).Truncate(time.Hour)

	cols := dao.BillingUsageHourly.Columns()
	var rows []*entity.BillingUsageHourly
	if err := dao.BillingUsageHourly.Ctx(ctx).
		Where(do.BillingUsageHourly{UserId: userID}).
		WhereGTE(cols.HourBucket, start).
		OrderAsc(cols.HourBucket).
		Scan(&rows); err != nil {
		return nil, gerror.Wrap(err, "查询个人计费用量明细失败")
	}

	labels := s.loadOwnedAppLabels(ctx, userID)
	report := aggregateUsageRows(rows, gran, start, now, labels)
	return report, nil
}

// AdminOverview 汇总全平台近 N 天的总消费、每日趋势、Top 消费用户与 Top 消费应用。
func (s *Service) AdminOverview(ctx context.Context, days int) (*AdminOverviewReport, error) {
	if days <= 0 || days > 365 {
		days = 30
	}
	now := time.Now()
	start := now.AddDate(0, 0, -days).Truncate(time.Hour)

	var rows []*entity.BillingUsageHourly
	if err := dao.BillingUsageHourly.Ctx(ctx).
		WhereGTE(dao.BillingUsageHourly.Columns().HourBucket, start).
		OrderAsc(dao.BillingUsageHourly.Columns().HourBucket).
		Scan(&rows); err != nil {
		return nil, gerror.Wrap(err, "查询全平台计费用量失败")
	}

	allLabels := loadAllAppLabels(ctx)
	agg := aggregateUsageRows(rows, "day", start, now, allLabels)

	// 按用户聚合 Top 消费榜
	var users []*entity.Users
	_ = dao.Users.Ctx(ctx).Scan(&users)
	userNames := make(map[int64]string, len(users))
	for _, u := range users {
		userNames[u.Id] = u.Username
	}
	userCostMap := make(map[int64]*TopUserCost)
	for _, r := range rows {
		u, ok := userCostMap[r.UserId]
		if !ok {
			name := userNames[r.UserId]
			if name == "" {
				name = fmt.Sprintf("user#%d", r.UserId)
			}
			u = &TopUserCost{UserID: r.UserId, Username: name}
			userCostMap[r.UserId] = u
		}
		u.CostTotalMicro += r.CostTotalMicro
		u.FnInvocations += r.FnInvocations
	}
	topUsers := make([]TopUserCost, 0, len(userCostMap))
	for _, u := range userCostMap {
		topUsers = append(topUsers, *u)
	}
	sort.Slice(topUsers, func(i, j int) bool {
		return topUsers[i].CostTotalMicro > topUsers[j].CostTotalMicro
	})
	if len(topUsers) > 10 {
		topUsers = topUsers[:10]
	}

	topApps := agg.Apps
	if len(topApps) > 10 {
		topApps = topApps[:10]
	}

	var accounts []*entity.UserBillingAccounts
	_ = dao.UserBillingAccounts.Ctx(ctx).Scan(&accounts)
	activeCnt, overdueCnt := 0, 0
	for _, a := range accounts {
		if a.Status == AccountStatusOverdue || a.Status == AccountStatusFrozen {
			overdueCnt++
		} else {
			activeCnt++
		}
	}

	return &AdminOverviewReport{
		Days:                days,
		TotalCostMicro:      agg.TotalCostMicro,
		CostFnMicro:         agg.CostFnMicro,
		CostDBMicro:         agg.CostDBMicro,
		TotalInvocations:    agg.TotalInvoc,
		ActiveAccountCount:  activeCnt,
		OverdueAccountCount: overdueCnt,
		DailySeries:         agg.Series,
		TopUsers:            topUsers,
		TopApps:             topApps,
	}, nil
}

func aggregateUsageRows(rows []*entity.BillingUsageHourly, gran string, start, end time.Time, appLabels map[int64]string) *UsageReport {
	report := &UsageReport{
		Granularity: gran,
		StartDate:   start.Format("2006-01-02"),
		EndDate:     end.Format("2006-01-02"),
	}

	seriesMap := make(map[string]*UsageSeriesPoint)
	appMap := make(map[int64]*UsageAppBreakdown)

	for _, r := range rows {
		rowEgress := r.FnEgressBytes + r.StorageEgressBytes + r.StaticEgressBytes
		rowStorage := r.DbStorageBytes + r.StorageBytes + r.StaticBytes

		report.TotalCostMicro += r.CostTotalMicro
		report.CostFnMicro += r.CostFnMicro
		report.CostDBMicro += r.CostDbMicro
		report.TotalInvoc += r.FnInvocations
		report.TotalVCPUSec += r.FnVcpuSec
		report.TotalIdleVCPUSec += r.FnIdleVcpuSec
		report.TotalGBs += r.FnGbs
		report.TotalIdleGBs += r.FnIdleGbs
		report.TotalEgress += rowEgress
		report.TotalRU += r.DbRu
		report.TotalWU += r.DbWu

		bKey := formatSeriesBucket(r.HourBucket.Time, gran)
		sp, ok := seriesMap[bKey]
		if !ok {
			sp = &UsageSeriesPoint{Bucket: bKey}
			seriesMap[bKey] = sp
		}
		sp.FnInvocations += r.FnInvocations
		sp.FnVCPUSec += r.FnVcpuSec
		sp.FnIdleVCPUSec += r.FnIdleVcpuSec
		sp.FnGBs += r.FnGbs
		sp.FnIdleGBs += r.FnIdleGbs
		sp.FnEgressBytes += rowEgress
		if rowStorage > sp.DBStorageBytes {
			sp.DBStorageBytes = rowStorage
		}
		sp.DBRU += r.DbRu
		sp.DBWU += r.DbWu
		sp.CostFnMicro += r.CostFnMicro
		sp.CostDBMicro += r.CostDbMicro
		sp.CostTotalMicro += r.CostTotalMicro

		ab, ok := appMap[r.AppId]
		if !ok {
			lbl := appLabels[r.AppId]
			if lbl == "" {
				lbl = fmt.Sprintf("应用 #%d", r.AppId)
			}
			ab = &UsageAppBreakdown{AppID: r.AppId, AppLabel: lbl}
			appMap[r.AppId] = ab
		}
		ab.FnInvocations += r.FnInvocations
		ab.FnVCPUSec += r.FnVcpuSec
		ab.FnIdleVCPUSec += r.FnIdleVcpuSec
		ab.FnGBs += r.FnGbs
		ab.FnIdleGBs += r.FnIdleGbs
		ab.FnEgressBytes += rowEgress
		if rowStorage > ab.DBStorageBytes {
			ab.DBStorageBytes = rowStorage
		}
		ab.DBRU += r.DbRu
		ab.DBWU += r.DbWu
		ab.CostFnMicro += r.CostFnMicro
		ab.CostDBMicro += r.CostDbMicro
		ab.CostTotalMicro += r.CostTotalMicro
	}

	seriesKeys := make([]string, 0, len(seriesMap))
	for k := range seriesMap {
		seriesKeys = append(seriesKeys, k)
	}
	sort.Strings(seriesKeys)
	report.Series = make([]UsageSeriesPoint, 0, len(seriesKeys))
	for _, k := range seriesKeys {
		report.Series = append(report.Series, *seriesMap[k])
	}

	report.Apps = make([]UsageAppBreakdown, 0, len(appMap))
	for _, ab := range appMap {
		report.Apps = append(report.Apps, *ab)
	}
	sort.Slice(report.Apps, func(i, j int) bool {
		return report.Apps[i].CostTotalMicro > report.Apps[j].CostTotalMicro
	})
	return report
}

func normalizeGranularity(g string) string {
	switch strings.ToLower(strings.TrimSpace(g)) {
	case "hour", "day", "month":
		return strings.ToLower(strings.TrimSpace(g))
	default:
		return "day"
	}
}

func formatSeriesBucket(t time.Time, gran string) string {
	switch gran {
	case "hour":
		return t.Format("01-02 15:00")
	case "month":
		return t.Format("2006-01")
	default:
		return t.Format("2006-01-02")
	}
}

func loadAllAppLabels(ctx context.Context) map[int64]string {
	out := make(map[int64]string)
	var wsList []*entity.Workspaces
	_ = dao.Workspaces.Ctx(ctx).Scan(&wsList)
	wsSlug := make(map[int64]string, len(wsList))
	for _, ws := range wsList {
		wsSlug[ws.Id] = ws.Slug
	}
	var apps []*entity.Apps
	_ = dao.Apps.Ctx(ctx).Scan(&apps)
	for _, a := range apps {
		out[a.Id] = fmt.Sprintf("%s/%s", wsSlug[a.WorkspaceId], a.Slug)
	}
	return out
}
