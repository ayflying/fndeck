package secguard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

func TestExtractRealClientIPAntiSpoofing(t *testing.T) {
	orig := CurrentConfig()
	defer ApplyConfig(orig)

	ApplyConfig(DefaultConfig())

	// 1. 直连公网客户端（非可信代理）伪造 X-Forwarded-For 必须被忽略
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	req1.RemoteAddr = "203.0.113.9:54321"
	req1.Header.Set("X-Forwarded-For", "1.2.3.4")
	req1.Header.Set("X-Real-IP", "5.6.7.8")
	if got := ExtractRealClientIP(req1); got != "203.0.113.9" {
		t.Fatalf("非可信代理来源不应信任伪造头，期望 203.0.113.9，实际 %s", got)
	}

	// 2. 经内网反代转发（172.17.0.2 属于默认 TrustedProxies），从右向左剔除可信代理取真实公网 IP
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "172.17.0.2:41234"
	req2.Header.Set("X-Forwarded-For", "9.9.9.9, 198.51.100.77, 10.0.0.5")
	if got := ExtractRealClientIP(req2); got != "198.51.100.77" {
		t.Fatalf("应从右向左取首个非可信代理 IP 198.51.100.77，实际 %s", got)
	}
}

func TestIPGuardWhitelistBlacklistScanAndAutoBan(t *testing.T) {
	t.Setenv("FNDECK_REDIS_URL", "")
	redisclient.Reset()
	defer redisclient.Reset()

	orig := CurrentConfig()
	defer ApplyConfig(orig)
	ResetLocalStateForTest()
	defer ResetLocalStateForTest()

	cfg := DefaultConfig()
	cfg.IPPerSecQPS = 2 // burst = 4
	cfg.AutoBanEnabled = true
	cfg.AutoBanWindowSec = 60
	cfg.AutoBanThreshold = 6
	cfg.AutoBanDurationSec = 120
	cfg.WhitelistIPs = []string{"198.51.100.10/32"}
	cfg.BlacklistIPs = []string{"203.0.113.0/24"}
	ApplyConfig(cfg)

	ctx := context.Background()

	// 白名单即使访问扫描路径或超 QPS 也豁免
	whiteReq := httptest.NewRequest(http.MethodGet, "/.env", nil)
	whiteReq.RemoteAddr = "198.51.100.10:1234"
	if _, dec := CheckRequest(ctx, whiteReq); dec != nil {
		t.Fatalf("白名单 IP 不应被拦截: %+v", dec)
	}

	// CIDR 黑名单直接返回 403
	blackReq := httptest.NewRequest(http.MethodGet, "/", nil)
	blackReq.RemoteAddr = "203.0.113.88:1234"
	if _, dec := CheckRequest(ctx, blackReq); dec == nil || dec.HTTPStatus != http.StatusForbidden {
		t.Fatalf("黑名单 CIDR 应返回 403，实际: %+v", dec)
	}

	// 普通公网 IP 扫 /.env（+5分）两次即超阈值 6 分 -> 触发自动临时封禁（403）
	scanReq := httptest.NewRequest(http.MethodGet, "/.env", nil)
	scanReq.RemoteAddr = "198.51.100.99:2222"
	if _, dec := CheckRequest(ctx, scanReq); dec == nil || dec.HTTPStatus != http.StatusNotFound {
		t.Fatalf("首次扫描 /.env 应被拦截返回 404，实际: %+v", dec)
	}
	_, _ = CheckRequest(ctx, scanReq) // 累计 10 >= 6，触发自动临时封禁

	normalReq := httptest.NewRequest(http.MethodGet, "/index.html", nil)
	normalReq.RemoteAddr = "198.51.100.99:2222"
	if _, dec := CheckRequest(ctx, normalReq); dec == nil || dec.HTTPStatus != http.StatusForbidden {
		t.Fatalf("自动临时封禁后常规请求应返回 403，实际: %+v", dec)
	}

	bans := ListActiveBans(ctx)
	if len(bans) != 1 || bans[0].IP != "198.51.100.99" {
		t.Fatalf("期望临时封禁列表包含 198.51.100.99，实际: %+v", bans)
	}

	// 解封后恢复访问
	if removed := UnbanIP(ctx, "198.51.100.99"); removed != 1 {
		t.Fatalf("期望解封数量为 1，实际 %d", removed)
	}
	if _, dec := CheckRequest(ctx, normalReq); dec != nil {
		t.Fatalf("解封后正常请求应放行，实际: %+v", dec)
	}
}

func TestColdStartGatePoolAndPerIP(t *testing.T) {
	t.Setenv("FNDECK_REDIS_URL", "")
	redisclient.Reset()
	defer redisclient.Reset()

	orig := CurrentConfig()
	defer ApplyConfig(orig)
	ResetLocalStateForTest()
	defer ResetLocalStateForTest()

	cfg := DefaultConfig()
	cfg.ColdStartMaxConcurrent = 2
	cfg.ColdStartIPPerMin = 2
	ApplyConfig(cfg)

	ctx := context.Background()

	// 同池应用 1 并发两发请求：共享 1 个槽位，只扣 1 次单 IP 配额
	rel1a, dec := AcquireColdStartSlot(ctx, 1, 101, "198.51.100.55")
	if dec != nil {
		t.Fatalf("应用 101 首次冷启动应放行: %+v", dec)
	}
	rel1b, dec := AcquireColdStartSlot(ctx, 1, 101, "198.51.100.55")
	if dec != nil {
		t.Fatalf("同应用 101 并发冷启动应共享槽位放行: %+v", dec)
	}

	// 同池应用 2 占满第 2 个并发槽位
	rel2, dec := AcquireColdStartSlot(ctx, 1, 102, "198.51.100.55")
	if dec != nil {
		t.Fatalf("应用 102 冷启动应放行: %+v", dec)
	}

	// 同池应用 3 超出池并发上限 2 -> 429
	if _, dec = AcquireColdStartSlot(ctx, 1, 103, "198.51.100.66"); dec == nil || dec.Code != "SEC_COLD_START_POOL_BUSY" {
		t.Fatalf("超过池并发上限应返回 SEC_COLD_START_POOL_BUSY，实际: %+v", dec)
	}

	// 释放应用 2 后，同一 IP 198.51.100.55 再唤醒第 3 个不同应用应触发单 IP 每分钟上限（2 次）
	rel2()
	if _, dec = AcquireColdStartSlot(ctx, 1, 104, "198.51.100.55"); dec == nil || dec.Code != "SEC_COLD_START_IP_LIMIT" {
		t.Fatalf("超过单 IP 每分钟冷启动上限应返回 SEC_COLD_START_IP_LIMIT，实际: %+v", dec)
	}

	rel1a()
	rel1b()
}

func TestSubdomainNegativeCache(t *testing.T) {
	orig := CurrentConfig()
	defer ApplyConfig(orig)
	InvalidateSubdomainCacheLocal("")
	defer InvalidateSubdomainCacheLocal("")

	cfg := DefaultConfig()
	cfg.SubdomainNotFoundTTLSec = 30
	ApplyConfig(cfg)

	if IsSubdomainNotFound("ghost-user1") {
		t.Fatalf("未标记前不应命中负缓存")
	}
	MarkSubdomainNotFound("Ghost-User1")
	if !IsSubdomainNotFound("ghost-user1") {
		t.Fatalf("标记后应命中泛域名 404 负缓存（忽略大小写）")
	}
	InvalidateSubdomainCacheLocal("ghost-user1")
	if IsSubdomainNotFound("ghost-user1") {
		t.Fatalf("主动失效后不应再命中负缓存")
	}
}
