// Package middleware 提供 HTTP 认证、角色门禁等 GoFrame 路由中间件。
package middleware

import (
	"net/http"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/net/ghttp"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/auth"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
)

// Service 提供路由中间件集合。
type Service struct {
	authSvc *auth.Service
}

// New 创建中间件服务实例。
func New() *Service {
	return &Service{
		authSvc: auth.New(),
	}
}

// AuthWithWhitelist 按 "METHOD /path" 白名单放行公开接口，其余统一执行 Bearer 认证。
func (s *Service) AuthWithWhitelist(publicRoutes map[string]struct{}) ghttp.HandlerFunc {
	return func(r *ghttp.Request) {
		key := strings.ToUpper(r.Method) + " " + r.URL.Path
		if _, ok := publicRoutes[key]; ok {
			r.Middleware.Next()
			return
		}
		s.Auth(r)
	}
}

// Auth 解析 Authorization Bearer（支持 JWT 与 fnd_ PAT），并将身份注入请求上下文。
func (s *Service) Auth(r *ghttp.Request) {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(strings.ToLower(header), "bearer ") {
		writeErrorJSON(r, http.StatusUnauthorized, gcode.CodeNotAuthorized.Code(), "缺少有效的 Bearer 访问令牌")
		return
	}

	rawToken := strings.TrimSpace(header[len("Bearer "):])
	authUser, err := s.authSvc.AuthenticateBearer(r.Context(), rawToken)
	if err != nil {
		writeErrorJSON(r, http.StatusUnauthorized, gcode.CodeNotAuthorized.Code(), err.Error())
		return
	}

	r.SetCtx(bizctx.WithAuthUser(r.Context(), authUser))
	r.Middleware.Next()
}

// SuperAdmin 限制仅平台超级管理员访问（若通过 PAT 调用，需同时具备 admin:write 或 * 范围）。
func (s *Service) SuperAdmin(r *ghttp.Request) {
	authUser := bizctx.GetAuthUser(r.Context())
	if authUser == nil || !authUser.IsSuperAdmin() || !authUser.HasScope(consts.ScopeAdminWrite) {
		writeErrorJSON(r, http.StatusForbidden, gcode.CodeNotAuthorized.Code(), "仅平台超级管理员可执行此操作")
		return
	}
	r.Middleware.Next()
}

// writeErrorJSON 输出标准 JSON 错误响应并设置 HTTP 状态码（使用 WriteHeader 避免附加状态文本污染 JSON）。
func writeErrorJSON(r *ghttp.Request, httpStatus, code int, message string) {
	r.Response.WriteHeader(httpStatus)
	r.Response.WriteJson(ghttp.DefaultHandlerResponse{
		Code:    code,
		Message: message,
	})
	r.Exit()
}
