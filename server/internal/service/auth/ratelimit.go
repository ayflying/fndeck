package auth

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/net/ghttp"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
)

const (
	loginFailMaxAttempts = 10
	loginFailWindow      = 10 * time.Minute
)

type localFailBucket struct {
	count     int
	expiresAt time.Time
}

var (
	loginRateMu    sync.Mutex
	localLoginFail = make(map[string]localFailBucket)
)

func extractLoginClientIP(ctx context.Context) string {
	if ip := secguard.ExtractRealClientIPFromContext(ctx); ip != "" {
		return ip
	}
	if r := ghttp.RequestFromCtx(ctx); r != nil {
		return strings.TrimSpace(r.GetClientIp())
	}
	return ""
}

// checkLoginRateLimit 校验登录账号与来源 IP 是否触发暴力破解冷却拦截。
func checkLoginRateLimit(ctx context.Context, account, clientIP string) error {
	for _, key := range buildLoginLimitKeys(account, clientIP) {
		if getLoginFailCount(ctx, key) >= loginFailMaxAttempts {
			return gerror.NewCode(gcode.CodeNotAuthorized, "登录失败次数过多，请 10 分钟后再试")
		}
	}
	return nil
}

// recordLoginFailure 记录一次登录失败（按账号与来源 IP 双维度计数，10 分钟窗口过期）。
func recordLoginFailure(ctx context.Context, account, clientIP string) {
	for _, key := range buildLoginLimitKeys(account, clientIP) {
		incrLoginFailCount(ctx, key)
	}
}

// clearLoginFailure 登录成功后清除账号维度失败计数，避免正常用户误锁。
func clearLoginFailure(ctx context.Context, account string) {
	acc := strings.ToLower(strings.TrimSpace(account))
	if acc == "" {
		return
	}
	key := "fnd:auth:login_fail:acc:" + acc
	if rdb := redisclient.Default(); rdb != nil {
		_ = rdb.Del(ctx, key).Err()
	}
	loginRateMu.Lock()
	delete(localLoginFail, key)
	loginRateMu.Unlock()
}

func buildLoginLimitKeys(account, clientIP string) []string {
	keys := make([]string, 0, 2)
	if acc := strings.ToLower(strings.TrimSpace(account)); acc != "" {
		keys = append(keys, "fnd:auth:login_fail:acc:"+acc)
	}
	if ip := strings.TrimSpace(clientIP); ip != "" {
		keys = append(keys, "fnd:auth:login_fail:ip:"+ip)
	}
	return keys
}

func getLoginFailCount(ctx context.Context, key string) int {
	if rdb := redisclient.Default(); rdb != nil {
		if n, err := rdb.Get(ctx, key).Int(); err == nil {
			return n
		}
	}
	now := time.Now()
	loginRateMu.Lock()
	defer loginRateMu.Unlock()
	if b, ok := localLoginFail[key]; ok {
		if now.Before(b.expiresAt) {
			return b.count
		}
		delete(localLoginFail, key)
	}
	return 0
}

func incrLoginFailCount(ctx context.Context, key string) {
	if rdb := redisclient.Default(); rdb != nil {
		pipe := rdb.Pipeline()
		incr := pipe.Incr(ctx, key)
		pipe.Expire(ctx, key, loginFailWindow)
		if _, err := pipe.Exec(ctx); err == nil && incr.Val() > 0 {
			return
		}
	}
	now := time.Now()
	loginRateMu.Lock()
	defer loginRateMu.Unlock()
	if len(localLoginFail) > 4096 {
		for k, v := range localLoginFail {
			if now.After(v.expiresAt) {
				delete(localLoginFail, k)
			}
		}
	}
	b := localLoginFail[key]
	if now.After(b.expiresAt) {
		b = localFailBucket{count: 1, expiresAt: now.Add(loginFailWindow)}
	} else {
		b.count++
	}
	localLoginFail[key] = b
}
