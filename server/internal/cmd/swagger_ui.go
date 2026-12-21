package cmd

import (
	"github.com/gogf/gf/v2/net/ghttp"
	"github.com/gogf/gf/v2/net/goai"

	"github.com/ayflying/fndeck/server/internal/consts"
)

// gfRedocV2Template 沿用 GoFrame 原版 Redoc 模板，仅将脚本地址从 redoc/latest 锁定为兼容的 v2.5.0。
// 原因：GoFrame v2.10.0 默认引用 cdn.redoc.ly/redoc/latest，上游升级到 Redoc 3.x 后改为 ESM 导出，
// 在普通 script 标签下会语法报错导致 /swagger 白屏；锁定 v2.5.0 UMD 版本可原样恢复官方界面且避免漂移。
const gfRedocV2Template = `
<!DOCTYPE html>
<html>
	<head>
	<title>fndeck API Reference</title>
	<meta charset="utf-8"/>
	<meta name="viewport" content="width=device-width, initial-scale=1">
	<meta name="theme-color" content="#0F172A"/>
	<link rel="icon" type="image/svg+xml" href="/favicon.svg"/>
	<link rel="icon" href="/favicon.ico" sizes="any"/>
	<style>
		body {
			margin:  0;
			padding: 0;
		}
	</style>
	</head>
	<body>
		<redoc spec-url="{SwaggerUIDocUrl}" show-object-schema-examples="true"></redoc>
		<script src="https://cdn.redoc.ly/redoc/v2.5.0/bundles/redoc.standalone.js"></script>
	</body>
</html>
`

// configureOpenAPI 配置 OpenAPI 元信息并设置锁定 Redoc v2.5.0 的 GoFrame 原版 Swagger 模板。
func configureOpenAPI(s *ghttp.Server) {
	oai := s.GetOpenApi()
	oai.Info = goai.Info{
		Title:       "fndeck API",
		Version:     "v" + consts.CurrentVersion(),
		Description: "fndeck 自托管异构云函数与弹性容器平台控制面及内置数据 API 文档",
	}
	s.SetSwaggerUITemplate(gfRedocV2Template)
}
