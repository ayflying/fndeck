package staticsite

import (
	"context"
	"testing"
	"time"

	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
)

// TestResolveForGatewayUnifiedRouting 验证统一静态托管路由规则：
//   - 未发后端版本（hasBackend=false）：所有路径按静态解析，支持目录 index.html 与 SPA 回退，不存在的带扩展名文件返回未命中；
//   - 已发后端版本（hasBackend=true）：/api 与 /api/* 永不拦截，非 /api/* 优先静态且在 spa_fallback=true 时支持 SPA 回退。
func TestResolveForGatewayUnifiedRouting(t *testing.T) {
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())
	artifact.ResetDefaultStore()
	defer artifact.ResetDefaultStore()

	ctx := context.Background()
	store := artifact.DefaultStore()
	if err := store.Put(ctx, "static/app_101/v1/index.html", []byte("<html>spa-root</html>")); err != nil {
		t.Fatalf("写入 index.html 失败: %v", err)
	}
	if err := store.Put(ctx, "static/app_101/v1/assets/app.js", []byte("console.log('ok')")); err != nil {
		t.Fatalf("写入 app.js 失败: %v", err)
	}
	if err := store.Put(ctx, "static/app_101/v1/docs/index.html", []byte("<html>docs</html>")); err != nil {
		t.Fatalf("写入 docs/index.html 失败: %v", err)
	}

	seedSnapshot := func(appID int64, spaFallback bool) {
		cacheMu.Lock()
		activeSite[appID] = &ActiveSiteSnapshot{
			VersionID:   1,
			VersionNo:   1,
			SpaFallback: spaFallback,
			Files: map[string]ManifestEntry{
				"index.html":      {Path: "index.html", StorageKey: "static/app_101/v1/index.html", ContentType: "text/html; charset=utf-8"},
				"assets/app.js":   {Path: "assets/app.js", StorageKey: "static/app_101/v1/assets/app.js", ContentType: "application/javascript"},
				"docs/index.html": {Path: "docs/index.html", StorageKey: "static/app_101/v1/docs/index.html", ContentType: "text/html; charset=utf-8"},
			},
			ExpiresAt: time.Now().Add(time.Minute),
		}
		cacheMu.Unlock()
	}
	t.Cleanup(func() {
		cacheMu.Lock()
		delete(activeSite, 101)
		delete(activeSite, 102)
		cacheMu.Unlock()
	})

	seedSnapshot(101, true)
	seedSnapshot(102, false)
	svc := New()

	cases := []struct {
		name       string
		appID      int64
		hasBackend bool
		reqPath    string
		wantHit    bool
		wantBody   string
	}{
		{"纯静态首页", 101, false, "/", true, "<html>spa-root</html>"},
		{"纯静态精确资源", 101, false, "/assets/app.js", true, "console.log('ok')"},
		{"纯静态子目录index", 101, false, "/docs", true, "<html>docs</html>"},
		{"纯静态SPA回退", 101, false, "/user/profile/42", true, "<html>spa-root</html>"},
		{"纯静态缺失文件不回退", 101, false, "/assets/missing.png", false, ""},
		{"混合模式/api透传后端", 101, true, "/api", false, ""},
		{"混合模式/api子路径透传后端", 101, true, "/api/v1/users", false, ""},
		{"混合模式精确静态命中", 101, true, "/assets/app.js", true, "console.log('ok')"},
		{"混合模式非API路径SPA回退", 101, true, "/dashboard/settings", true, "<html>spa-root</html>"},
		{"混合模式关闭SPA不回退", 102, true, "/dashboard/settings", false, ""},
		{"混合模式缺失扩展名文件透传", 101, true, "/favicon.ico", false, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, data, hit := svc.ResolveForGateway(ctx, tc.appID, tc.hasBackend, tc.reqPath)
			if hit != tc.wantHit {
				t.Fatalf("path=%s hasBackend=%v 期望命中=%v 实际=%v", tc.reqPath, tc.hasBackend, tc.wantHit, hit)
			}
			if tc.wantHit && string(data) != tc.wantBody {
				t.Fatalf("path=%s 期望内容=%q 实际=%q", tc.reqPath, tc.wantBody, string(data))
			}
		})
	}
}

func TestSelectStaticVersionsToPrune(t *testing.T) {
	mk := func(id int64, ver int, active bool, manifest string) *entity.AppStaticSites {
		return &entity.AppStaticSites{
			Id:           id,
			VersionNo:    ver,
			IsActive:     active,
			ManifestJson: manifest,
		}
	}
	rows := []*entity.AppStaticSites{
		mk(3, 3, true, `{"index.html":{"path":"index.html","storage_key":"static/app_1/v3/index.html"},"logo.png":{"path":"logo.png","storage_key":"static/app_1/v1/logo.png"}}`),
		mk(2, 2, false, `{"index.html":{"path":"index.html","storage_key":"static/app_1/v2/index.html"},"logo.png":{"path":"logo.png","storage_key":"static/app_1/v1/logo.png"}}`),
		mk(1, 1, false, `{"index.html":{"path":"index.html","storage_key":"static/app_1/v1/index.html"},"logo.png":{"path":"logo.png","storage_key":"static/app_1/v1/logo.png"}}`),
	}
	// 单活模式（maxKeep=1）：仅保留当前生效的 v3，清理 v2 和 v1；同时保护被 v3 复用的 v1/logo.png
	del, kept := selectStaticVersionsToPrune(rows, maxRetainedStaticVersions)
	if len(del) != 2 || del[0].VersionNo != 2 || del[1].VersionNo != 1 {
		t.Fatalf("期望清理全部历史版本 v2/v1 并仅保留生效 v3，实际待删=%+v", del)
	}
	if _, ok := kept["static/app_1/v3/index.html"]; !ok {
		t.Fatalf("生效版本 v3 的 index.html 应在 kept 中受保护")
	}
	if _, ok := kept["static/app_1/v1/logo.png"]; !ok {
		t.Fatalf("被生效版本复用的存储键 static/app_1/v1/logo.png 应在 kept 中受保护")
	}
	if _, ok := kept["static/app_1/v2/index.html"]; ok {
		t.Fatalf("已淘汰的 v2/index.html 不应保留在 kept 中")
	}
}
