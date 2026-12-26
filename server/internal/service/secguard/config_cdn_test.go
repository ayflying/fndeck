package secguard

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExtractRealClientIPWithCDNHeadersAndAntiSpoofing(t *testing.T) {
	orig := CurrentConfig()
	t.Cleanup(func() { ApplyConfig(orig) })

	// 1. TrustCDNHeaders=false 时，即便来自可信代理也不信任 CF-Connecting-IP（防自建反代未剥离头被伪造）
	cfg := DefaultConfig()
	cfg.TrustedProxies = []string{"10.0.0.0/8", "173.245.48.0/20"}
	cfg.TrustCDNHeaders = false
	ApplyConfig(cfg)

	req := httptest.NewRequest(http.MethodGet, "https://app.fn.test/", nil)
	req.RemoteAddr = "10.0.0.5:43210"
	req.Header.Set("CF-Connecting-IP", "1.1.1.1")
	req.Header.Set("X-Forwarded-For", "8.8.8.8, 10.0.0.5")
	if ip := ExtractRealClientIP(req); ip != "8.8.8.8" {
		t.Fatalf("关闭 TrustCDNHeaders 时应取 XFF 最右非可信 IP 8.8.8.8，实际=%s", ip)
	}

	// 2. 开启 TrustCDNHeaders=true 且来自可信代理时，优先信任 CF-Connecting-IP / True-Client-IP
	cfg.TrustCDNHeaders = true
	ApplyConfig(cfg)
	if ip := ExtractRealClientIP(req); ip != "1.1.1.1" {
		t.Fatalf("开启 TrustCDNHeaders 时应优先提取 CF-Connecting-IP 1.1.1.1，实际=%s", ip)
	}

	reqTrue := httptest.NewRequest(http.MethodGet, "https://app.fn.test/", nil)
	reqTrue.RemoteAddr = "173.245.48.10:12345"
	reqTrue.Header.Set("True-Client-IP", "9.9.9.9")
	if ip := ExtractRealClientIP(reqTrue); ip != "9.9.9.9" {
		t.Fatalf("应提取 True-Client-IP 9.9.9.9，实际=%s", ip)
	}

	// 3. 直连攻击者（RemoteAddr 不在 TrustedProxies）伪造 CF-Connecting-IP 与 XFF 必须被完全忽略
	reqEvil := httptest.NewRequest(http.MethodGet, "https://app.fn.test/", nil)
	reqEvil.RemoteAddr = "203.0.113.77:55555"
	reqEvil.Header.Set("CF-Connecting-IP", "127.0.0.1")
	reqEvil.Header.Set("X-Forwarded-For", "127.0.0.1")
	if ip := ExtractRealClientIP(reqEvil); ip != "203.0.113.77" {
		t.Fatalf("安全漏洞：不可信来源伪造头生效，期望 203.0.113.77，实际=%s", ip)
	}
}
