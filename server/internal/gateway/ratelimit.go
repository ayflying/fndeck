package gateway

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/time/rate"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

// redisRateLimitScript 在单次原子 Lua 调用中完成秒级计数与过期设置，兼容 Redis Cluster。
var redisRateLimitScript = redis.NewScript(`
local current = redis.call("INCR", KEYS[1])
if current == 1 then
	redis.call("EXPIRE", KEYS[1], ARGV[2])
end
if current > tonumber(ARGV[1]) then
	return 0
end
return 1
`)

// allowQPS 校验目标应用的 QPS 限流：
// 启用 Redis 时走分布式原子限流（支持多副本 Hub 共享精确阈值），未启用或 Redis 短暂异常时降级至本地令牌桶。
func (g *Gateway) allowQPS(ctx context.Context, appID int64, qps int) bool {
	if qps <= 0 {
		qps = 20
	}
	if rc := redisclient.Default(); rc != nil {
		// 使用带 Hash Tag 的键名，保证兼容 Redis Cluster；允许短时 2 倍突刺与本地令牌桶语义一致
		sec := time.Now().Unix()
		key := fmt.Sprintf("fnd:rl:{app:%d}:%d", appID, sec)
		rCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		allowed, err := redisRateLimitScript.Run(rCtx, rc, []string{key}, qps*2, 3).Int()
		cancel()
		if err == nil {
			return allowed == 1
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	al, ok := g.limiters[appID]
	if !ok || al.qps != qps {
		al = &appLimiter{
			qps:     qps,
			limiter: rate.NewLimiter(rate.Limit(qps), qps*2),
		}
		g.limiters[appID] = al
	}
	return al.limiter.Allow()
}
