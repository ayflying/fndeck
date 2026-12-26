package gateway

import (
	"net/http"
	"strings"
	"testing"
)

func TestEnsureVaryHostIdempotent(t *testing.T) {
	h := make(http.Header)
	h.Set("Vary", "Accept-Encoding")
	EnsureVaryHost(h)
	EnsureVaryHost(h)

	joined := strings.Join(h.Values("Vary"), ", ")
	if !strings.Contains(joined, "Accept-Encoding") || !strings.Contains(joined, "Host") {
		t.Fatalf("Vary 应同时保留 Accept-Encoding 与 Host，实际=%q", joined)
	}
	if strings.Count(strings.ToLower(joined), "host") != 1 {
		t.Fatalf("重复调用 ensureVaryHost 不应重复追加 Host，实际=%q", joined)
	}
}

func TestApplyStaticSiteCacheHeaders(t *testing.T) {
	htmlHdr := make(http.Header)
	ApplyStaticSiteCacheHeaders(htmlHdr, "text/html; charset=utf-8")
	if got := htmlHdr.Get("Cache-Control"); got != "private, no-cache, must-revalidate" {
		t.Fatalf("HTML 静态页应禁止共享代理缓存，实际=%q", got)
	}
	if !strings.Contains(strings.ToLower(strings.Join(htmlHdr.Values("Vary"), ",")), "host") {
		t.Fatalf("HTML 静态页应携带 Vary: Host")
	}

	jsHdr := make(http.Header)
	ApplyStaticSiteCacheHeaders(jsHdr, "application/javascript; charset=utf-8")
	if got := jsHdr.Get("Cache-Control"); got != "private, max-age=300" {
		t.Fatalf("JS 资源应仅允许浏览器 private 缓存，实际=%q", got)
	}
	if strings.Contains(strings.ToLower(jsHdr.Get("Cache-Control")), "public") {
		t.Fatalf("静态托管响应禁止下发 public 缓存指令")
	}
}

func TestSanitizeMultiTenantCacheHeaders(t *testing.T) {
	// 1. 租户返回 public, max-age=600, s-maxage=3600 -> 降级为 private, max-age=600 并追加 Vary: Host
	h1 := make(http.Header)
	h1.Set("Cache-Control", "public, max-age=600, s-maxage=3600")
	SanitizeMultiTenantCacheHeaders(http.StatusOK, h1)
	if got := h1.Get("Cache-Control"); got != "private, max-age=600" {
		t.Fatalf("public/s-maxage 必须降级为 private，实际=%q", got)
	}
	if !strings.Contains(strings.ToLower(strings.Join(h1.Values("Vary"), ",")), "host") {
		t.Fatalf("必须追加 Vary: Host")
	}

	// 2. 租户仅返回 max-age=120（无 private）-> 补齐 private
	h2 := make(http.Header)
	h2.Set("Cache-Control", "max-age=120")
	SanitizeMultiTenantCacheHeaders(http.StatusOK, h2)
	if got := h2.Get("Cache-Control"); got != "private, max-age=120" {
		t.Fatalf("裸 max-age 应补齐 private，实际=%q", got)
	}

	// 3. no-store 保持不变
	h3 := make(http.Header)
	h3.Set("Cache-Control", "no-store")
	SanitizeMultiTenantCacheHeaders(http.StatusOK, h3)
	if got := h3.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("no-store 应原样保留，实际=%q", got)
	}

	// 4. WebSocket 101 升级响应不改写
	h4 := make(http.Header)
	SanitizeMultiTenantCacheHeaders(http.StatusSwitchingProtocols, h4)
	if len(h4) != 0 {
		t.Fatalf("101 升级响应不应被附加缓存头，实际=%+v", h4)
	}
}
