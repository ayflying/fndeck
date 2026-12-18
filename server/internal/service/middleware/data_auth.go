package middleware

import (
	"net/http"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/net/ghttp"

	"github.com/ayflying/fndeck/server/internal/service/appdata"
)

// AppDataAuth 校验迷你应用通过 FNDECK_DATA_TOKEN 调用内置数据 API 的身份，
// 并将解析出的 app_id 注入上下文，强隔离各应用的 KV 与集合命名空间。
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
	r.Middleware.Next()
}
