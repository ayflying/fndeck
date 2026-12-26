package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSanitizeTenantResponseHeadersPreventsCrossAppCookiePoisoning(t *testing.T) {
	hdr := make(http.Header)
	hdr.Set("Cache-Control", "public, max-age=600")
	hdr.Set("X-Accel-Redirect", "/internal/secret")
	hdr.Set("X-Sendfile", "/etc/passwd")
	hdr.Add("Set-Cookie", "evil=1; Domain=.fn.yunloli.cn; Path=/; HttpOnly")
	hdr.Add("Set-Cookie", "other=2; Domain=victim-ws2.fn.yunloli.cn; Path=/")
	hdr.Add("Set-Cookie", "own=3; Domain=app1-ws1.fn.yunloli.cn; Path=/; Secure")

	SanitizeTenantResponseHeaders(http.StatusOK, hdr, "app1-ws1.fn.yunloli.cn:443")

	if hdr.Get("X-Accel-Redirect") != "" || hdr.Get("X-Sendfile") != "" {
		t.Fatalf("必须剥离租户返回的内部代理指令头")
	}
	if strings.Contains(strings.ToLower(hdr.Get("Cache-Control")), "public") {
		t.Fatalf("租户 Cache-Control public 必须被降级为 private，实际=%q", hdr.Get("Cache-Control"))
	}
	cookies := hdr.Values("Set-Cookie")
	if len(cookies) != 3 {
		t.Fatalf("期望保留 3 条 Set-Cookie，实际=%v", cookies)
	}
	if strings.Contains(strings.ToLower(cookies[0]), "domain=") {
		t.Fatalf("指向父域名 .fn.yunloli.cn 的 Cookie 必须剥离 Domain 退化为 Host-Only，实际=%q", cookies[0])
	}
	if !strings.Contains(cookies[0], "HttpOnly") {
		t.Fatalf("剥离宽泛 Domain 不应破坏其他安全属性，实际=%q", cookies[0])
	}
	if strings.Contains(strings.ToLower(cookies[1]), "domain=") {
		t.Fatalf("指向其他应用的 Cookie Domain 必须被剥离，实际=%q", cookies[1])
	}
	if !strings.Contains(strings.ToLower(cookies[2]), "domain=app1-ws1.fn.yunloli.cn") {
		t.Fatalf("指向当前应用精确域名的 Cookie 应正常保留，实际=%q", cookies[2])
	}
}

func TestStripExternalInternalHeaders(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "https://app1-ws1.fn.yunloli.cn/", nil)
	req.Header.Set("X-Fndeck-Workspace", "spoofed-ws")
	req.Header.Set("X-Fndeck-App", "spoofed-app")
	req.Header.Set("X-Fndeck-Custom-Domain", "victim.example.com")
	req.Header.Set("X-Fndeck-Client-IP", "127.0.0.1")
	req.Header.Set("X-Fndeck-Token", "valid-app-token")

	StripExternalInternalHeaders(req)

	for _, h := range []string{"X-Fndeck-Workspace", "X-Fndeck-App", "X-Fndeck-Custom-Domain", "X-Fndeck-Client-IP"} {
		if req.Header.Get(h) != "" {
			t.Fatalf("外部伪造内部头 %s 未被剥离", h)
		}
	}
	if req.Header.Get("X-Fndeck-Token") != "valid-app-token" {
		t.Fatalf("应用级访问令牌头 X-Fndeck-Token 不应被误删")
	}
}
