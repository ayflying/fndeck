package auth

import (
	"context"
	"testing"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

func TestLoginRateLimit(t *testing.T) {
	ctx := context.Background()
	acc := "brute_test_user"
	ip := "203.0.113.99"
	ipKey := "fnd:auth:login_fail:ip:" + ip

	cleanup := func() {
		clearLoginFailure(ctx, acc)
		loginRateMu.Lock()
		delete(localLoginFail, ipKey)
		loginRateMu.Unlock()
		if rdb := redisclient.Default(); rdb != nil {
			_ = rdb.Del(ctx, ipKey).Err()
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	for i := 0; i < loginFailMaxAttempts; i++ {
		if err := checkLoginRateLimit(ctx, acc, ip); err != nil {
			t.Fatalf("第 %d 次失败前不应被限流: %v", i+1, err)
		}
		recordLoginFailure(ctx, acc, ip)
	}
	if err := checkLoginRateLimit(ctx, acc, ip); err == nil {
		t.Fatal("连续失败达到阈值后必须触发限流拦截")
	}

	clearLoginFailure(ctx, acc)
	// 换一个 IP 后，账号维度已清零应恢复放行
	if err := checkLoginRateLimit(ctx, acc, "203.0.113.100"); err != nil {
		t.Fatalf("清除账号失败计数后应放行: %v", err)
	}
}
