package cmd

import (
	"context"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/os/gcmd"

	ctrlAuth "github.com/ayflying/fndeck/server/internal/controller/auth"
	ctrlToken "github.com/ayflying/fndeck/server/internal/controller/token"
	ctrlWorkspace "github.com/ayflying/fndeck/server/internal/controller/workspace"
	svcMiddleware "github.com/ayflying/fndeck/server/internal/service/middleware"
)

// RegisterRoutes 统一装配 Hub 的 HTTP 路由与中间件，供主进程与集成测试复用。
func RegisterRoutes(s *ghttp.Server) {
	var (
		middlewareSvc = svcMiddleware.New()
		publicRoutes  = map[string]struct{}{
			"POST /api/v1/auth/register": {},
			"POST /api/v1/auth/login":    {},
		}
	)

	// 健康检查接口（免鉴权，用于容器探针与前置反代健康探测）
	s.BindHandler("GET:/health", func(r *ghttp.Request) {
		r.Response.WriteJson(g.Map{
			"status": "ok",
		})
	})

	// 平台控制面 REST API
	s.Group("/api/v1", func(group *ghttp.RouterGroup) {
		group.Middleware(
			ghttp.MiddlewareHandlerResponse,
			middlewareSvc.AuthWithWhitelist(publicRoutes),
		)
		group.Bind(
			ctrlAuth.NewV1(),
			ctrlWorkspace.NewV1(),
			ctrlToken.NewV1(),
		)
	})
}

var (
	Main = gcmd.Command{
		Name:  "main",
		Usage: "main",
		Brief: "start fndeck hub http server",
		Func: func(ctx context.Context, parser *gcmd.Parser) (err error) {
			s := g.Server()
			RegisterRoutes(s)
			s.Run()
			return nil
		},
	}
)
