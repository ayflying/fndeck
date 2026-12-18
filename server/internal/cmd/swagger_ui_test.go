package cmd

import (
	"strings"
	"testing"

	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/consts"
)

func TestConfigureOpenAPIEmbeddedTemplate(t *testing.T) {
	if !strings.Contains(embeddedSwaggerUITemplate, "{SwaggerUIDocUrl}") {
		t.Fatalf("Swagger 模板缺少 {SwaggerUIDocUrl} 占位符")
	}
	if strings.Contains(embeddedSwaggerUITemplate, "https://") || strings.Contains(embeddedSwaggerUITemplate, "http://") {
		t.Fatalf("Swagger 模板不应依赖外部 HTTP/HTTPS CDN 资源")
	}

	s := g.Server("test-openapi-swagger")
	configureOpenAPI(s)
	if s.GetOpenApi().Info.Title != "fndeck API" {
		t.Fatalf("期望 OpenAPI 标题为 fndeck API，实际为 %q", s.GetOpenApi().Info.Title)
	}
	if wantVer := "v" + consts.CurrentVersion(); s.GetOpenApi().Info.Version != wantVer {
		t.Fatalf("期望 OpenAPI 版本为 %q，实际为 %q", wantVer, s.GetOpenApi().Info.Version)
	}
}
