package middleware

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/net/ghttp"

	"github.com/ayflying/fndeck/server/internal/service/appdata"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
)

// AppDataAuth 校验迷你应用通过 FNDECK_DATA_TOKEN 调用内置数据 API 的身份，
// 注入 app_id 隔离命名空间，并在请求前后执行按量计费欠费/每日上限拦截与 RU/WU 计量。
func (s *Service) AppDataAuth(r *ghttp.Request) {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(strings.ToLower(header), "bearer ") {
		writeErrorJSON(r, http.StatusUnauthorized, gcode.CodeNotAuthorized.Code(), "缺少有效的应用数据令牌 FNDECK_DATA_TOKEN")
		return
	}
	plainToken := strings.TrimSpace(header[len("Bearer "):])
	appID, err := appdata.New().AuthenticateDataToken(r.Context(), plainToken)
	if err != nil {
		writeErrorJSON(r, http.StatusUnauthorized, gcode.CodeNotAuthorized.Code(), err.Error())
		return
	}
	r.SetCtx(appdata.WithDataAppID(r.Context(), appID))

	// 跨节点池数据搬迁冻结窗口保护：仅在搬迁 PG/Redis 时返回 503，防止迁移期间脏写导致数据不一致
	if migrationguard.IsAppDataFrozen(r.Context(), appID) {
		writeErrorJSON(r, http.StatusServiceUnavailable, http.StatusServiceUnavailable, migrationguard.MsgDataFrozen)
		return
	}

	// 判定当前数据请求属于读操作（RU）还是写操作（WU）
	rawBody := r.GetBody()
	isRead := isDataReadRequest(r.Method, r.URL.Path, rawBody)
	checkKind := billing.CheckKindDataWrite
	if isRead {
		checkKind = billing.CheckKindDataRead
	}

	meter := billing.DefaultMeter()
	meta, _ := meter.ResolveAppOwnerMeta(r.Context(), appID)
	if meta != nil {
		if reason := meter.CheckAllowed(r.Context(), meta.OwnerUserID, appID, checkKind); reason != nil {
			writeErrorJSON(r, reason.HTTPStatus, reason.HTTPStatus, reason.Message)
			return
		}
	}

	startedAt := time.Now()
	r.Middleware.Next()

	// 仅对正常完成的数据层请求记录 RU / WU（读按响应每 4KB 向上取整，写按请求体每 1KB 向上取整）
	if r.GetError() != nil || r.Response.Status >= 400 {
		return
	}
	var ru, wu int64
	if isRead {
		respBytes := int64(r.Response.BufferLength())
		ru = billing.CalcReadUnits(respBytes)
		meter.RecordDataUsage(r.Context(), appID, ru, 0)
	} else {
		wu = billing.CalcWriteUnits(int64(len(rawBody)))
		meter.RecordDataUsage(r.Context(), appID, 0, wu)
	}
	// 对走 Hub /data/v1/sql* HTTP 代理的 SQL 请求登记抵扣量，供 PG 原生统计视图增量采样去重防双算
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.URL.Path)), "/data/v1/sql") {
		meter.RecordHTTPSQLUsage(r.Context(), appID, ru, wu)
	}

	// 将数据层 SQL / KV / 集合读写消耗事件推往 OTLP（仅记操作类型、脱敏摘要与 RU/WU，绝不记录参数值与结果体）
	// /data/v1/files 的上传与下载由云存储路由单独打点，避免同一请求在明细中重复统计。
	if meta != nil && !isStorageFileTransferPath(r.Method, r.URL.Path) {
		op, target := describeDataOperation(r.Method, r.URL.Path, rawBody, isRead)
		telemetry.Default().RecordUsageEvent(telemetry.UsageEventRecord{
			UserID:      meta.OwnerUserID,
			WorkspaceID: meta.WorkspaceID,
			AppID:       appID,
			Workspace:   meta.WorkspaceSlug,
			App:         meta.AppSlug,
			Category:    telemetry.CategoryData,
			Operation:   op,
			Target:      target,
			Method:      r.Method,
			Path:        r.URL.Path,
			Status:      r.Response.Status,
			LatencyMs:   float64(time.Since(startedAt).Microseconds()) / 1000.0,
			DBRU:        ru,
			DBWU:        wu,
		})
	}
}

func isStorageFileTransferPath(method, path string) bool {
	p := strings.TrimRight(strings.ToLower(strings.TrimSpace(path)), "/")
	m := strings.ToUpper(strings.TrimSpace(method))
	return (p == "/data/v1/files" && m == http.MethodPut) || (p == "/data/v1/files/download" && m == http.MethodGet)
}

// describeDataOperation 从数据层请求提取归因操作名与脱敏目标摘要（SQL 只保留语句文本，不带 params 参数值）。
func describeDataOperation(method, path string, rawBody []byte, isRead bool) (op, target string) {
	p := strings.TrimSpace(path)
	low := strings.ToLower(p)
	suffix := "write"
	if isRead {
		suffix = "read"
	}
	switch {
	case strings.HasPrefix(low, "/data/v1/sql"):
		op = "sql_" + suffix
		if strings.HasSuffix(low, "/batch") {
			var batchReq struct {
				Statements []struct {
					SQL string `json:"sql"`
				} `json:"statements"`
			}
			if json.Unmarshal(rawBody, &batchReq) == nil && len(batchReq.Statements) > 0 {
				first := collapseSpaces(batchReq.Statements[0].SQL)
				if len(batchReq.Statements) > 1 {
					return op, first + " (+" + string(rune('0'+minInt(len(batchReq.Statements)-1, 9))) + " stmts)"
				}
				return op, first
			}
			return op, "/data/v1/sql/batch"
		}
		var sqlReq struct {
			SQL string `json:"sql"`
		}
		if json.Unmarshal(rawBody, &sqlReq) == nil && strings.TrimSpace(sqlReq.SQL) != "" {
			return op, collapseSpaces(sqlReq.SQL)
		}
		return op, p
	case strings.HasPrefix(low, "/data/v1/kv"):
		op = "kv_" + suffix
		key := strings.TrimPrefix(p, "/data/v1/kv")
		key = strings.TrimLeft(key, "/")
		if key == "" {
			return op, "kv/*"
		}
		return op, "kv:" + key
	case strings.HasPrefix(low, "/data/v1/collections"):
		op = "collection_" + suffix
		rest := strings.TrimPrefix(p, "/data/v1/collections")
		rest = strings.TrimLeft(rest, "/")
		if rest == "" {
			return op, "collections"
		}
		return op, "col:" + strings.SplitN(rest, "/", 2)[0]
	default:
		return "data_" + suffix, p
	}
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func isDataReadRequest(method, path string, rawBody []byte) bool {
	m := strings.ToUpper(strings.TrimSpace(method))
	if m == http.MethodGet || m == http.MethodHead {
		return true
	}
	p := strings.ToLower(strings.TrimSpace(path))
	if m == http.MethodPost && strings.HasSuffix(p, "/sql") && !strings.HasSuffix(p, "/sql/batch") {
		return billing.IsReadOnlySQL(rawBody)
	}
	return false
}
