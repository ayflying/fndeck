package cmd

import (
	"strings"
	"testing"

	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/consts"
)

func TestConfigureOpenAPIRedocV2Template(t *testing.T) {
	if !strings.Contains(gfRedocV2Template, `{SwaggerUIDocUrl}`) {
		t.Fatalf("Swagger 模板缺少 {SwaggerUIDocUrl} 占位符")
	}
	if strings.Contains(gfRedocV2Template, `/redoc/latest/`) {
		t.Fatalf("Swagger 模板禁止使用 redoc/latest（上游 3.x ESM 会导致白屏）")
	}
	if !strings.Contains(gfRedocV2Template, `redoc/v2.5.0/bundles/redoc.standalone.js`) {
		t.Fatalf("Swagger 模板应锁定为 Redoc v2.5.0 兼容版本")
	}
	if !strings.Contains(gfRedocV2Template, `href="/favicon.svg"`) || !strings.Contains(gfRedocV2Template, `href="/favicon.ico"`) {
		t.Fatalf("Swagger 模板缺少网页图标（favicon.svg / favicon.ico）声明")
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
