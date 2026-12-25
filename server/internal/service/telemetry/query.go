package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
)

// AccessLogItem 是观测台返回的单条扣费/访问日志。原始字段保留，便于前端展开排查。
type AccessLogItem map[string]any

// AccessLogQuery 定义历史日志明细查询条件（租户归属由服务端强制绑定，不接受客户端自由 SQL）。
type AccessLogQuery struct {
	UserID      int64
	WorkspaceID int64
	AppID       int64
	Workspace   string
	App         string
	Category    string // all / fn / cron / static / data / storage
	StatusGroup string // all / error / 5xx
	Keyword     string
	From        time.Time
	To          time.Time
	Limit       int
	Offset      int
}

// CategorySummary 表示单一计费分类在时间窗内的消耗汇总。
type CategorySummary struct {
	Category    string  `json:"category"`
	Count       int64   `json:"count"`
	Errors      int64   `json:"errors"`
	EgressBytes int64   `json:"egress_bytes"`
	DBRU        int64   `json:"db_ru"`
	DBWU        int64   `json:"db_wu"`
	AvgMs       float64 `json:"avg_ms"`
}

// AnalysisBucket 表示 OpenObserve histogram 聚合返回的单时间桶消耗趋势。
type AnalysisBucket struct {
	Time        string `json:"time"`
	Start       string `json:"start,omitempty"`
	End         string `json:"end,omitempty"`
	Count       int64  `json:"count"`
	Errors      int64  `json:"errors"`
	EgressBytes int64  `json:"egress_bytes"`
	DataUnits   int64  `json:"data_units"`
}

// CostRankItem 表示 Top 消耗排行单条记录（流量 / 耗时 / 数据读写共用轻量结构）。
type CostRankItem struct {
	Category    string  `json:"category"`
	Operation   string  `json:"operation,omitempty"`
	Target      string  `json:"target"`
	Count       int64   `json:"count"`
	Errors      int64   `json:"errors,omitempty"`
	EgressBytes int64   `json:"egress_bytes,omitempty"`
	TotalMs     float64 `json:"total_ms,omitempty"`
	AvgMs       float64 `json:"avg_ms,omitempty"`
	DBRU        int64   `json:"db_ru,omitempty"`
	DBWU        int64   `json:"db_wu,omitempty"`
}

// AppCostAnalysis 是完全由 OpenObserve SQL 聚合生成的单应用费用去向与访问分析。
type AppCostAnalysis struct {
	Enabled          bool              `json:"enabled"`
	Range            string            `json:"range"`
	TotalEvents      int64             `json:"total_events"`
	TotalErrors      int64             `json:"total_errors"`
	ErrorRate        float64           `json:"error_rate"`
	TotalEgressBytes int64             `json:"total_egress_bytes"`
	TotalDBRU        int64             `json:"total_db_ru"`
	TotalDBWU        int64             `json:"total_db_wu"`
	AvgLatencyMs     float64           `json:"avg_latency_ms"`
	Categories       []CategorySummary `json:"categories"`
	Series           []AnalysisBucket  `json:"series"`
	TopEgress        []CostRankItem    `json:"top_egress"`
	TopLatency       []CostRankItem    `json:"top_latency"`
	TopDataOps       []CostRankItem    `json:"top_data_ops"`
	Warning          string            `json:"warning,omitempty"`
}

type openObserveHTTPError struct {
	StatusCode int
	Code       int
	Message    string
}

func (e *openObserveHTTPError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("日志观测查询失败（HTTP %d, code=%d）: %s", e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("日志观测查询失败（HTTP %d）", e.StatusCode)
}

func isStreamNotFoundErr(err error) bool {
	var oErr *openObserveHTTPError
	return errors.As(err, &oErr) && (oErr.Code == 20002 || strings.Contains(strings.ToLower(oErr.Message), "stream not found"))
}

func isFieldNotFoundErr(err error) bool {
	var oErr *openObserveHTTPError
	if !errors.As(err, &oErr) {
		return false
	}
	msg := strings.ToLower(oErr.Message)
	return oErr.Code == 20004 || strings.Contains(msg, "unknown field") || strings.Contains(msg, "no field named")
}

// ResolveTimeRange 将预设时间窗（15m / 1h / 6h / 24h / 7d）转为标准区间与 histogram 桶粒度，防止无上限扫描。
func ResolveTimeRange(rangeKey string, legacyMinutes int) (normalized string, from, to time.Time, bucketInterval string) {
	to = time.Now()
	switch strings.ToLower(strings.TrimSpace(rangeKey)) {
	case "15m":
		return "15m", to.Add(-15 * time.Minute), to, "1 minute"
	case "6h":
		return "6h", to.Add(-6 * time.Hour), to, "15 minute"
	case "24h":
		return "24h", to.Add(-24 * time.Hour), to, "1 hour"
	case "7d":
		return "7d", to.Add(-7 * 24 * time.Hour), to, "6 hour"
	case "1h":
		return "1h", to.Add(-time.Hour), to, "5 minute"
	default:
		if legacyMinutes > 0 && legacyMinutes <= 30 {
			return "15m", to.Add(-time.Duration(legacyMinutes) * time.Minute), to, "1 minute"
		}
		return "1h", to.Add(-time.Hour), to, "5 minute"
	}
}

// QueryAccessLogs 通过服务端凭据代理查询指定应用的历史扣费与访问日志明细。
// 租户条件全部在服务端强制绑定，不接受客户端自由 SQL，防止跨租户查询。
func (m *Manager) QueryAccessLogs(ctx context.Context, q AccessLogQuery) ([]AccessLogItem, error) {
	cfg := m.CurrentConfig()
	if !cfg.Enabled || !cfg.EnableLogs {
		return nil, gerror.New("应用日志观测未启用")
	}
	if q.Limit <= 0 || q.Limit > 200 {
		q.Limit = 100
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	if q.Offset > 2000 {
		q.Offset = 2000
	}
	q.From, q.To = clampQueryWindow(q.From, q.To)

	streamSQL := sqlStreamName(resolveLogStreamName(cfg))
	where := buildAccessLogWhere(q, true)
	sql := fmt.Sprintf("SELECT * FROM %s WHERE %s ORDER BY _timestamp DESC LIMIT %d OFFSET %d", streamSQL, where, q.Limit, q.Offset)
	hits, err := m.runOpenObserveSQL(ctx, cfg, sql, q.From, q.To, q.Offset, q.Limit)
	if err != nil {
		if isStreamNotFoundErr(err) {
			return []AccessLogItem{}, nil
		}
		// 兼容旧版流尚未包含 fndeck_category / fndeck_target 等新列时的降级查询
		if isFieldNotFoundErr(err) {
			fallbackWhere := buildAccessLogWhere(q, false)
			fallbackSQL := fmt.Sprintf("SELECT * FROM %s WHERE %s ORDER BY _timestamp DESC LIMIT %d OFFSET %d", streamSQL, fallbackWhere, q.Limit, q.Offset)
			hits, err = m.runOpenObserveSQL(ctx, cfg, fallbackSQL, q.From, q.To, q.Offset, q.Limit)
			if err != nil {
				if isStreamNotFoundErr(err) {
					return []AccessLogItem{}, nil
				}
				return nil, err
			}
		} else {
			return nil, err
		}
	}
	return hits, nil
}

// QueryAppAnalysis 直接通过 OpenObserve SQL 聚合生成应用费用去向与访问分析，Hub 侧不自研聚合引擎。
func (m *Manager) QueryAppAnalysis(ctx context.Context, workspace, app string, userID, appID int64, rangeKey string, legacyMinutes int) (*AppCostAnalysis, error) {
	normRange, from, to, interval := ResolveTimeRange(rangeKey, legacyMinutes)
	out := &AppCostAnalysis{
		Enabled:    false,
		Range:      normRange,
		Categories: []CategorySummary{},
		Series:     []AnalysisBucket{},
		TopEgress:  []CostRankItem{},
		TopLatency: []CostRankItem{},
		TopDataOps: []CostRankItem{},
	}

	cfg := m.CurrentConfig()
	if !cfg.Enabled || !cfg.EnableLogs || resolveSearchBaseURL(cfg) == "" {
		return out, nil
	}
	out.Enabled = true

	streamSQL := sqlStreamName(resolveLogStreamName(cfg))
	tenantWhere := buildTenantWhere(userID, appID, workspace, app)

	// 并发执行 5 条轻量 SQL（受时间窗与租户条件严格裁剪），全部由 OpenObserve 计算
	var (
		wg            sync.WaitGroup
		mu            sync.Mutex
		catHits       []AccessLogItem
		seriesHits    []AccessLogItem
		egressHits    []AccessLogItem
		latencyHits   []AccessLogItem
		dataHits      []AccessLogItem
		fatalErr      error
		streamMissing bool
		legacySchema  bool
	)

	recordSubErr := func(err error, allowFieldFallback bool) {
		if err == nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if isStreamNotFoundErr(err) {
			streamMissing = true
			return
		}
		if allowFieldFallback && isFieldNotFoundErr(err) {
			legacySchema = true
			return
		}
		if fatalErr == nil {
			fatalErr = err
		}
	}

	wg.Add(5)

	// 1. 按计费分类聚合总量、错误数、出网流量、RU/WU 与平均耗时
	go func() {
		defer wg.Done()
		sql := fmt.Sprintf(
			"SELECT fndeck_category AS category, COUNT(*) AS cnt, "+
				"SUM(CASE WHEN http_response_status_code >= 400 THEN 1 ELSE 0 END) AS err_cnt, "+
				"COALESCE(SUM(fndeck_egress_bytes), 0) AS egress_bytes, "+
				"COALESCE(SUM(fndeck_db_ru), 0) AS db_ru, "+
				"COALESCE(SUM(fndeck_db_wu), 0) AS db_wu, "+
				"COALESCE(AVG(fndeck_latency_ms), 0) AS avg_ms "+
				"FROM %s WHERE %s GROUP BY fndeck_category",
			streamSQL, tenantWhere,
		)
		hits, err := m.runOpenObserveSQL(ctx, cfg, sql, from, to, 0, 20)
		if err != nil && isFieldNotFoundErr(err) {
			// 兼容旧版流：降级统计基础请求量与错误数
			fallbackSQL := fmt.Sprintf(
				"SELECT 'fn' AS category, COUNT(*) AS cnt, "+
					"SUM(CASE WHEN http_response_status_code >= 400 THEN 1 ELSE 0 END) AS err_cnt "+
					"FROM %s WHERE %s",
				streamSQL, tenantWhere,
			)
			hits, err = m.runOpenObserveSQL(ctx, cfg, fallbackSQL, from, to, 0, 10)
			if err == nil {
				mu.Lock()
				legacySchema = true
				catHits = hits
				mu.Unlock()
				return
			}
		}
		if err != nil {
			recordSubErr(err, true)
			return
		}
		mu.Lock()
		catHits = hits
		mu.Unlock()
	}()

	// 2. 时间桶趋势（OpenObserve 原生 histogram 函数）
	go func() {
		defer wg.Done()
		sql := fmt.Sprintf(
			"SELECT histogram(_timestamp, '%s') AS bucket, COUNT(*) AS cnt, "+
				"SUM(CASE WHEN http_response_status_code >= 400 THEN 1 ELSE 0 END) AS err_cnt, "+
				"COALESCE(SUM(fndeck_egress_bytes), 0) AS egress_bytes, "+
				"COALESCE(SUM(fndeck_db_ru), 0) + COALESCE(SUM(fndeck_db_wu), 0) AS data_units "+
				"FROM %s WHERE %s GROUP BY bucket ORDER BY bucket ASC",
			interval, streamSQL, tenantWhere,
		)
		hits, err := m.runOpenObserveSQL(ctx, cfg, sql, from, to, 0, 120)
		if err != nil && isFieldNotFoundErr(err) {
			fallbackSQL := fmt.Sprintf(
				"SELECT histogram(_timestamp, '%s') AS bucket, COUNT(*) AS cnt, "+
					"SUM(CASE WHEN http_response_status_code >= 400 THEN 1 ELSE 0 END) AS err_cnt "+
					"FROM %s WHERE %s GROUP BY bucket ORDER BY bucket ASC",
				interval, streamSQL, tenantWhere,
			)
			hits, err = m.runOpenObserveSQL(ctx, cfg, fallbackSQL, from, to, 0, 120)
		}
		if err != nil {
			recordSubErr(err, true)
			return
		}
		mu.Lock()
		seriesHits = hits
		mu.Unlock()
	}()

	// 3. 出网流量消耗 Top 10（定位打爆流量的接口 / 静态文件 / 云存储文件）
	go func() {
		defer wg.Done()
		sql := fmt.Sprintf(
			"SELECT fndeck_category AS category, fndeck_target AS target, COUNT(*) AS cnt, "+
				"COALESCE(SUM(fndeck_egress_bytes), 0) AS egress_bytes "+
				"FROM %s WHERE %s AND fndeck_egress_bytes > 0 "+
				"GROUP BY fndeck_category, fndeck_target ORDER BY egress_bytes DESC LIMIT 10",
			streamSQL, tenantWhere,
		)
		hits, err := m.runOpenObserveSQL(ctx, cfg, sql, from, to, 0, 10)
		if err != nil {
			recordSubErr(err, true)
			return
		}
		mu.Lock()
		egressHits = hits
		mu.Unlock()
	}()

	// 4. 云函数算力耗时 Top 10（定位最耗算力/最慢的接口与定时任务）
	go func() {
		defer wg.Done()
		sql := fmt.Sprintf(
			"SELECT fndeck_category AS category, fndeck_target AS target, COUNT(*) AS cnt, "+
				"SUM(CASE WHEN http_response_status_code >= 400 THEN 1 ELSE 0 END) AS err_cnt, "+
				"COALESCE(SUM(fndeck_latency_ms), 0) AS total_ms, "+
				"COALESCE(AVG(fndeck_latency_ms), 0) AS avg_ms "+
				"FROM %s WHERE %s AND fndeck_category IN ('fn', 'cron') "+
				"GROUP BY fndeck_category, fndeck_target ORDER BY total_ms DESC LIMIT 10",
			streamSQL, tenantWhere,
		)
		hits, err := m.runOpenObserveSQL(ctx, cfg, sql, from, to, 0, 10)
		if err != nil {
			recordSubErr(err, true)
			return
		}
		mu.Lock()
		latencyHits = hits
		mu.Unlock()
	}()

	// 5. 数据读写 RU/WU 消耗 Top 10（定位最耗数据库/KV 读写的 SQL 与键）
	go func() {
		defer wg.Done()
		sql := fmt.Sprintf(
			"SELECT fndeck_operation AS operation, fndeck_target AS target, COUNT(*) AS cnt, "+
				"COALESCE(SUM(fndeck_db_ru), 0) AS db_ru, "+
				"COALESCE(SUM(fndeck_db_wu), 0) AS db_wu "+
				"FROM %s WHERE %s AND fndeck_category = 'data' "+
				"GROUP BY fndeck_operation, fndeck_target ORDER BY (COALESCE(SUM(fndeck_db_ru), 0) + COALESCE(SUM(fndeck_db_wu), 0)) DESC LIMIT 10",
			streamSQL, tenantWhere,
		)
		hits, err := m.runOpenObserveSQL(ctx, cfg, sql, from, to, 0, 10)
		if err != nil {
			recordSubErr(err, true)
			return
		}
		mu.Lock()
		dataHits = hits
		mu.Unlock()
	}()

	wg.Wait()

	if streamMissing {
		return out, nil
	}
	if fatalErr != nil && len(catHits) == 0 && len(seriesHits) == 0 {
		return nil, fatalErr
	}

	var weightedLatency float64
	for _, row := range catHits {
		cnt := toInt64(row["cnt"])
		if cnt <= 0 {
			continue
		}
		cat := normalizeCategory(toString(row["category"]), CategoryFn)
		errs := toInt64(row["err_cnt"])
		egress := toInt64(row["egress_bytes"])
		ru := toInt64(row["db_ru"])
		wu := toInt64(row["db_wu"])
		avgMs := round1(toFloat64(row["avg_ms"]))

		out.Categories = append(out.Categories, CategorySummary{
			Category:    cat,
			Count:       cnt,
			Errors:      errs,
			EgressBytes: egress,
			DBRU:        ru,
			DBWU:        wu,
			AvgMs:       avgMs,
		})
		out.TotalEvents += cnt
		out.TotalErrors += errs
		out.TotalEgressBytes += egress
		out.TotalDBRU += ru
		out.TotalDBWU += wu
		weightedLatency += avgMs * float64(cnt)
	}
	sort.Slice(out.Categories, func(i, j int) bool {
		return categoryOrder(out.Categories[i].Category) < categoryOrder(out.Categories[j].Category)
	})
	if out.TotalEvents > 0 {
		out.ErrorRate = round1(float64(out.TotalErrors) * 100 / float64(out.TotalEvents))
		out.AvgLatencyMs = round1(weightedLatency / float64(out.TotalEvents))
	}

	out.Series = buildDenseSeries(seriesHits, from, to, normRange)

	for _, row := range egressHits {
		out.TopEgress = append(out.TopEgress, CostRankItem{
			Category:    normalizeCategory(toString(row["category"]), CategoryFn),
			Target:      defaultTarget(toString(row["target"])),
			Count:       toInt64(row["cnt"]),
			EgressBytes: toInt64(row["egress_bytes"]),
		})
	}
	for _, row := range latencyHits {
		out.TopLatency = append(out.TopLatency, CostRankItem{
			Category: normalizeCategory(toString(row["category"]), CategoryFn),
			Target:   defaultTarget(toString(row["target"])),
			Count:    toInt64(row["cnt"]),
			Errors:   toInt64(row["err_cnt"]),
			TotalMs:  round1(toFloat64(row["total_ms"])),
			AvgMs:    round1(toFloat64(row["avg_ms"])),
		})
	}
	for _, row := range dataHits {
		out.TopDataOps = append(out.TopDataOps, CostRankItem{
			Category:  CategoryData,
			Operation: toString(row["operation"]),
			Target:    defaultTarget(toString(row["target"])),
			Count:     toInt64(row["cnt"]),
			DBRU:      toInt64(row["db_ru"]),
			DBWU:      toInt64(row["db_wu"]),
		})
	}

	if legacySchema {
		out.Warning = "当前日志流中暂无新版流量/读写字段，产生新请求后将自动展示完整费用归因榜单。"
	}
	return out, nil
}

func (m *Manager) runOpenObserveSQL(ctx context.Context, cfg OTLPConfig, sql string, from, to time.Time, offset, size int) ([]AccessLogItem, error) {
	base := resolveSearchBaseURL(cfg)
	if base == "" {
		return nil, gerror.New("未配置日志观测查询地址")
	}
	// OpenObserve /_search 强制要求微秒级时间戳（UnixMicro），毫秒会导致命中空窗口
	payload := map[string]any{
		"query": map[string]any{
			"sql":        sql,
			"start_time": from.UnixMicro(),
			"end_time":   to.UnixMicro(),
			"from":       offset,
			"size":       size,
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/_search", strings.NewReader(string(raw)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range cfg.Headers {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			req.Header.Set(strings.TrimSpace(k), strings.TrimSpace(v))
		}
	}
	if stream := resolveLogStreamName(cfg); stream != "" {
		req.Header.Set("stream-name", stream)
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errResp struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &errResp)
		return nil, &openObserveHTTPError{
			StatusCode: resp.StatusCode,
			Code:       errResp.Code,
			Message:    strings.TrimSpace(errResp.Message),
		}
	}
	var decoded struct {
		Hits []AccessLogItem `json:"hits"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, err
	}
	if decoded.Hits == nil {
		return []AccessLogItem{}, nil
	}
	return decoded.Hits, nil
}

func resolveSearchBaseURL(cfg OTLPConfig) string {
	base := strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(cfg.LogsEndpoint), "/")
	}
	base = strings.TrimSuffix(base, "/v1/logs")
	base = strings.TrimSuffix(base, "/v1/metrics")
	return base
}

func clampQueryWindow(from, to time.Time) (time.Time, time.Time) {
	if to.IsZero() {
		to = time.Now()
	}
	if from.IsZero() || !from.Before(to) {
		from = to.Add(-time.Hour)
	}
	// 最长限制 7 天，避免单次大跨度扫描压垮 OpenObserve
	const maxWindow = 7 * 24 * time.Hour
	if to.Sub(from) > maxWindow {
		from = to.Add(-maxWindow)
	}
	return from, to
}

func buildTenantWhere(userID, appID int64, _, app string) string {
	return fmt.Sprintf(
		"fndeck_user_id = %d AND fndeck_app_id = %d AND fndeck_app = '%s'",
		userID, appID, sqlQuote(app),
	)
}

func buildAccessLogWhere(q AccessLogQuery, includeExtendedFields bool) string {
	conds := []string{buildTenantWhere(q.UserID, q.AppID, q.Workspace, q.App)}
	if includeExtendedFields {
		switch strings.ToLower(strings.TrimSpace(q.Category)) {
		case CategoryFn, CategoryCron, CategoryStatic, CategoryData, CategoryStorage:
			conds = append(conds, fmt.Sprintf("fndeck_category = '%s'", strings.ToLower(strings.TrimSpace(q.Category))))
		}
	}
	switch strings.ToLower(strings.TrimSpace(q.StatusGroup)) {
	case "error":
		conds = append(conds, "http_response_status_code >= 400")
	case "5xx":
		conds = append(conds, "http_response_status_code >= 500")
	}
	if kw := strings.TrimSpace(q.Keyword); kw != "" {
		escaped := sqlQuote(kw)
		if includeExtendedFields {
			conds = append(conds, fmt.Sprintf("(body ILIKE '%%%s%%' OR fndeck_target ILIKE '%%%s%%')", escaped, escaped))
		} else {
			conds = append(conds, fmt.Sprintf("body ILIKE '%%%s%%'", escaped))
		}
	}
	return strings.Join(conds, " AND ")
}

func categoryOrder(cat string) int {
	switch cat {
	case CategoryFn:
		return 1
	case CategoryCron:
		return 2
	case CategoryStatic:
		return 3
	case CategoryData:
		return 4
	case CategoryStorage:
		return 5
	default:
		return 99
	}
}

func defaultTarget(s string) string {
	if strings.TrimSpace(s) == "" {
		return "/"
	}
	return s
}

func bucketStepDuration(rangeKey string) time.Duration {
	switch rangeKey {
	case "15m":
		return time.Minute
	case "6h":
		return 15 * time.Minute
	case "24h":
		return time.Hour
	case "7d":
		return 6 * time.Hour
	default:
		return 5 * time.Minute
	}
}

// buildDenseSeries 按时间窗步长补全连续等距时间轴，避免 OpenObserve 仅返回非空桶导致前端时间轴失真。
func buildDenseSeries(seriesHits []AccessLogItem, from, to time.Time, rangeKey string) []AnalysisBucket {
	step := bucketStepDuration(rangeKey)
	start := from.UTC().Truncate(step)
	end := to.UTC().Truncate(step)
	if end.Before(start) {
		end = start
	}

	byUnix := make(map[int64]AnalysisBucket, len(seriesHits))
	for _, row := range seriesHits {
		ts, ok := parseBucketTime(row["bucket"])
		if !ok {
			continue
		}
		key := ts.UTC().Truncate(step).Unix()
		cur := byUnix[key]
		cur.Count += toInt64(row["cnt"])
		cur.Errors += toInt64(row["err_cnt"])
		cur.EgressBytes += toInt64(row["egress_bytes"])
		cur.DataUnits += toInt64(row["data_units"])
		byUnix[key] = cur
	}

	out := make([]AnalysisBucket, 0, int(end.Sub(start)/step)+1)
	for t := start; !t.After(end); t = t.Add(step) {
		item := byUnix[t.Unix()]
		item.Time = formatBucketTime(t, rangeKey)
		item.Start = t.UTC().Format(time.RFC3339)
		item.End = t.Add(step).UTC().Format(time.RFC3339)
		out = append(out, item)
	}
	return out
}

func parseBucketTime(v any) (time.Time, bool) {
	s := strings.TrimSpace(toString(v))
	if s == "" {
		return time.Time{}, false
	}
	// OpenObserve histogram 默认返回不带 Z 的 UTC 时间串（如 2026-12-25T07:00:00），Go time.Parse 默认按 UTC 解析。
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func formatBucketTime(t time.Time, rangeKey string) string {
	local := t.Local()
	if rangeKey == "7d" || rangeKey == "24h" {
		return local.Format("01-02 15:04")
	}
	return local.Format("15:04")
}

func toString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int64:
		return strconv.FormatInt(x, 10)
	case json.Number:
		return x.String()
	default:
		return fmt.Sprint(x)
	}
}

func toInt64(v any) int64 {
	switch x := v.(type) {
	case nil:
		return 0
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(math.Round(x))
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n
		}
		if f, err := x.Float64(); err == nil {
			return int64(math.Round(f))
		}
		return 0
	case string:
		s := strings.TrimSpace(x)
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return int64(math.Round(f))
		}
		return 0
	default:
		return 0
	}
}

func toFloat64(v any) float64 {
	switch x := v.(type) {
	case nil:
		return 0
	case float64:
		return x
	case int64:
		return float64(x)
	case int:
		return float64(x)
	case json.Number:
		f, _ := x.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	default:
		return 0
	}
}

func sqlQuote(s string) string { return strings.ReplaceAll(s, "'", "''") }

func sqlStreamName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "default"
	}
	for _, r := range name {
		if !(r == '_' || r == '-' || r == '.' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return "default"
		}
	}
	return `"` + strconv.Quote(name)[1:len(strconv.Quote(name))-1] + `"`
}
