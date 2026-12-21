package sysconfig

import "testing"

func TestDefaultDomainAndPublicScheme(t *testing.T) {
	prev := generalCfg
	prevLoaded := generalLoaded
	t.Cleanup(func() {
		generalMu.Lock()
		generalCfg = prev
		generalLoaded = prevLoaded
		generalMu.Unlock()
	})

	if got := NormalizeBaseDomain("  https://*.FN.Yunloli.CN/ "); got != "fn.yunloli.cn" {
		t.Fatalf("域名归一化不符合预期: got=%q", got)
	}

	// 1. 未加载热配置时按环境变量生效
	generalMu.Lock()
	generalCfg = GeneralConfig{AllowRegister: true, SiteTitle: "fndeck"}
	generalLoaded = false
	generalMu.Unlock()
	t.Setenv("FNDECK_BASE_DOMAIN", "fn.env.example")
	t.Setenv("FNDECK_PUBLIC_SCHEME", "http")
	if got := DefaultDomain(); got != "fn.env.example" {
		t.Fatalf("应回落至环境变量域名，got=%q", got)
	}
	if got := PublicScheme(); got != "http" {
		t.Fatalf("未加载热配置时应回落环境变量协议 http，got=%q", got)
	}

	// 2. 热配置有值时立即覆盖环境变量
	setGeneralCache(GeneralConfig{
		AllowRegister: true,
		SiteTitle:     "fndeck",
		DefaultDomain: "fn.yunloli.cn",
		EnableHTTPS:   true,
	})
	if got := DefaultDomain(); got != "fn.yunloli.cn" {
		t.Fatalf("热配置域名应覆盖环境变量，got=%q", got)
	}
	if got := PublicScheme(); got != "https" {
		t.Fatalf("热配置 EnableHTTPS=true 应返回 https，got=%q", got)
	}

	// 3. 热配置关闭 HTTPS 时立即切换回 http
	setGeneralCache(GeneralConfig{
		AllowRegister: true,
		SiteTitle:     "fndeck",
		DefaultDomain: "",
		EnableHTTPS:   false,
	})
	t.Setenv("FNDECK_BASE_DOMAIN", "")
	if got := DefaultDomain(); got != "fn.local.test" {
		t.Fatalf("默认兜底域名不符合预期，got=%q", got)
	}
	if got := PublicScheme(); got != "http" {
		t.Fatalf("热配置 EnableHTTPS=false 应返回 http，got=%q", got)
	}
}
