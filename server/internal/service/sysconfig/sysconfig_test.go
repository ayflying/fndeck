package sysconfig

import "testing"

func TestDefaultDomainPriorityAndNormalize(t *testing.T) {
	// 还原全局内存配置，避免污染同进程其他测试
	prev := generalCfg
	t.Cleanup(func() {
		setGeneralCache(prev)
	})

	if got := NormalizeBaseDomain("  https://*.FN.Yunloli.CN/ "); got != "fn.yunloli.cn" {
		t.Fatalf("域名归一化不符合预期: got=%q", got)
	}

	// 1. 热配置为空时优先回落到环境变量 FNDECK_BASE_DOMAIN
	setGeneralCache(GeneralConfig{AllowRegister: true, SiteTitle: "fndeck", DefaultDomain: ""})
	t.Setenv("FNDECK_BASE_DOMAIN", "fn.env.example")
	if got := DefaultDomain(); got != "fn.env.example" {
		t.Fatalf("应回落至环境变量域名，got=%q", got)
	}

	// 2. 热配置有值时立即覆盖环境变量
	setGeneralCache(GeneralConfig{AllowRegister: true, SiteTitle: "fndeck", DefaultDomain: "fn.yunloli.cn"})
	if got := DefaultDomain(); got != "fn.yunloli.cn" {
		t.Fatalf("热配置域名应覆盖环境变量，got=%q", got)
	}

	// 3. 均为空时兜底 fn.local.test
	setGeneralCache(GeneralConfig{AllowRegister: true, SiteTitle: "fndeck", DefaultDomain: ""})
	t.Setenv("FNDECK_BASE_DOMAIN", "")
	if got := DefaultDomain(); got != "fn.local.test" {
		t.Fatalf("默认兜底域名不符合预期，got=%q", got)
	}
}
