package secguard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWAFScanPathNormalizationAndHostValidation(t *testing.T) {
	// 1. 绕过变体扫描路径必须全部被识别拦截
	maliciousPaths := []string{
		"//.env",
		"/./.env",
		"/%2eenv",
		"/api/../.env",
		"/wp-admin",
		"/WP-ADMIN/index.php",
		"/phpinfo.php",
		"/actuator/heapdump",
		"/files/..%2f..%2fetc/passwd",
		"/app/test%00.png",
		"/dir\\secret",
	}
	for _, p := range maliciousPaths {
		if !IsSuspiciousScanPath(p) {
			t.Fatalf("恶意扫描或目录穿越路径未被拦截: %q", p)
		}
	}

	// 2. 合法业务路径不得误杀
	normalPaths := []string{
		"/",
		"/health",
		"/api/v1/apps",
		"/assets/index-abc123.js",
		"/docs/getting-started",
	}
	for _, p := range normalPaths {
		if IsSuspiciousScanPath(p) {
			t.Fatalf("正常路径不应被扫描防火墙误杀: %q", p)
		}
	}

	// 3. 畸形超长 Host 与非法字符拦截
	if ValidateRequestHost(strings.Repeat("a", 260) + ".fn.test.local") {
		t.Fatalf("超过 255 字节的畸形 Host 应被拦截")
	}
	if ValidateRequestHost("bad host.fn.test.local") || ValidateRequestHost("a..b.fn.test.local") {
		t.Fatalf("含空格或连续点号的非法 Host 应被拦截")
	}
	if !ValidateRequestHost("app1-ws1.fn.test.local:8000") || !ValidateRequestHost("127.0.0.1:8000") {
		t.Fatalf("合法 Host 应放行")
	}
}

func TestTunnelAuthBruteforceAndIPConnFloodGuard(t *testing.T) {
	ResetLocalStateForTest()
	cfg := DefaultConfig()
	cfg.AutoBanThreshold = 10
	cfg.AutoBanDurationSec = 300
	ApplyConfig(cfg)
	t.Cleanup(func() {
		ApplyConfig(DefaultConfig())
		ResetLocalStateForTest()
	})

	ctx := context.Background()
	attackerIP := "203.0.113.88"
	req := httptest.NewRequest(http.MethodGet, "http://hub.local/gateway/connect", nil)
	req.RemoteAddr = attackerIP + ":54321"

	// 连续 2 次伪造令牌认证失败（2 * 5 >= 10）即触发自动拉黑，第 3 次前置门禁直接 403 拒绝
	RecordAuthFailure(ctx, req, "gateway_bad_token")
	RecordAuthFailure(ctx, req, "gateway_bad_token")
	if _, dec := CheckTunnelAuthPrecheck(ctx, req); dec == nil || dec.HTTPStatus != http.StatusForbidden {
		t.Fatalf("爆破控制隧道令牌后前置门禁应返回 403，实际=%+v", dec)
	}

	// 单 IP 并发连接闸门：超限拦截并在 release 后立即恢复
	clientIP := "198.51.100.22"
	rel1, dec1 := AcquireIPConnSlot(ctx, clientIP, 2)
	rel2, dec2 := AcquireIPConnSlot(ctx, clientIP, 2)
	if dec1 != nil || dec2 != nil {
		t.Fatalf("未超上限的并发连接应放行")
	}
	_, dec3 := AcquireIPConnSlot(ctx, clientIP, 2)
	if dec3 == nil || dec3.HTTPStatus != http.StatusTooManyRequests {
		t.Fatalf("超出单 IP 并发连接上限应返回 429，实际=%+v", dec3)
	}
	rel1()
	rel3, dec4 := AcquireIPConnSlot(ctx, clientIP, 2)
	if dec4 != nil {
		t.Fatalf("释放连接槽位后应允许新连接进入，实际=%+v", dec4)
	}
	rel2()
	rel3()
}
