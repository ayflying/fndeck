package cmd

import (
	_ "embed"

	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/net/goai"

	"github.com/ayflying/fndeck/server/internal/consts"
)

//go:embed swagger_ui.html
var embeddedSwaggerUITemplate string

// configureOpenAPI 配置 OpenAPI 元信息与离线自包含的接口文档页面。
// 说明：GoFrame v2.10.0 默认 Swagger 模板直接引用外网 cdn.redoc.ly/redoc/latest，
// 一方面 Redoc v3 已改为 ES Module 导致非 module script 语法报错白屏，另一方面
// 自托管局域网环境不应依赖公网 CDN，因此改用内嵌零外链的交互式文档页。
func configureOpenAPI(s *ghttp.Server) {
	oai := s.GetOpenApi()
	oai.Info = goai.Info{
		Title:       "fndeck API",
		Version:     "v" + consts.CurrentVersion(),
		Description: "fndeck 自托管异构云函数与弹性容器平台控制面及内置数据 API 文档",
	}
	s.SetSwaggerUITemplate(embeddedSwaggerUITemplate)
}
