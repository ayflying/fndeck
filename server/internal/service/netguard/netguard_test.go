package netguard

import (
	"net"
	"testing"
)

func TestValidateOutboundURLAndBlockedIP(t *testing.T) {
	blockedURLs := []string{
		"",
		"ftp://example.com/hook",
		"http://127.0.0.1:8080/admin",
		"http://localhost/health",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.7.122.184:18000/api",
		"http://172.17.0.1:5080/",
		"http://192.168.1.1/",
		"http://100.64.0.1/",
		"http://[::1]:8000/",
		"http://service.internal/hook",
		"http://printer.local/hook",
	}
	for _, u := range blockedURLs {
		if err := ValidateOutboundURL(u); err == nil {
			t.Fatalf("预期拦截危险回调地址 %q，但被放行", u)
		}
	}

	allowedURLs := []string{
		"https://oapi.dingtalk.com/robot/send?access_token=abc",
		"https://hooks.slack.com/services/T00/B00/XXX",
		"https://1.1.1.1/webhook",
	}
	for _, u := range allowedURLs {
		if err := ValidateOutboundURL(u); err != nil {
			t.Fatalf("预期放行公网回调地址 %q，但报错: %v", u, err)
		}
	}

	if !IsBlockedIP(net.ParseIP("100.64.12.3")) {
		t.Fatal("100.64.0.0/10 CGNAT/P2P 网段必须被拦截")
	}
	if IsBlockedIP(net.ParseIP("8.8.8.8")) {
		t.Fatal("公网 IP 8.8.8.8 不应被拦截")
	}
}
