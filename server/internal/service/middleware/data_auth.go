package middleware

import (
	"net/http"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/net/ghttp"

	"github.com/ayflying/fndeck/server/internal/service/appdata"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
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

	r.Middleware.Next()

	// 仅对正常完成的数据层请求记录 RU / WU（读按响应每 4KB 向上取整，写按请求体每 1KB 向上取整）
	if r.GetError() != nil || r.Response.Status >= 400 {
		return
	}
	if isRead {
		respBytes := int64(r.Response.BufferLength())
		meter.RecordDataUsage(r.Context(), appID, billing.CalcReadUnits(respBytes), 0)
	} else {
		meter.RecordDataUsage(r.Context(), appID, 0, billing.CalcWriteUnits(int64(len(rawBody))))
	}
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
