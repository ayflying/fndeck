package secguard

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

var (
	coldStartMu    sync.Mutex
	poolWakingApps = make(map[int64]map[int64]int) // poolID -> appID -> in-flight 唤醒请求数
	localColdIPMin = make(map[string]localCounter) // ip -> 1 分钟窗口冷启动触发次数
)

// AcquireColdStartSlot 在网关准备唤醒休眠（replicas == 0）应用前申请冷启动并发闸门：
//  1. 同一应用并发首包共享同一个节点池槽位（避免单个正常页面的多个并发 API 请求互相误杀）；
//  2. 单节点池同时冷启动的不同应用数不超过 ColdStartMaxConcurrent，防止批量轮询唤醒撑爆宿主机内存；
//  3. 同一来源 IP 每分钟触发的新冷启动次数不超过 ColdStartIPPerMin（白名单豁免），超限记异常分并返 429。
//
// 返回值 release 必须在请求结束时调用（defer release()）。
func AcquireColdStartSlot(ctx context.Context, poolID, appID int64, clientIP string) (func(), *BlockDecision) {
	noop := func() {}
	cfg := CurrentConfig()
	if !cfg.Enabled || appID <= 0 {
		return noop, nil
	}

	coldStartMu.Lock()
	apps := poolWakingApps[poolID]
	if apps == nil {
		apps = make(map[int64]int)
		poolWakingApps[poolID] = apps
	}
	alreadyWaking := apps[appID] > 0
	if !alreadyWaking && cfg.ColdStartMaxConcurrent > 0 && len(apps) >= cfg.ColdStartMaxConcurrent {
		coldStartMu.Unlock()
		return noop, &BlockDecision{
			HTTPStatus: http.StatusTooManyRequests,
			Code:       "SEC_COLD_START_POOL_BUSY",
			Message:    "当前节点池同时唤醒的应用较多，请数秒后重试",
		}
	}
	apps[appID]++
	coldStartMu.Unlock()

	release := func() {
		coldStartMu.Lock()
		if m := poolWakingApps[poolID]; m != nil {
			m[appID]--
			if m[appID] <= 0 {
				delete(m, appID)
			}
			if len(m) == 0 {
				delete(poolWakingApps, poolID)
			}
		}
		coldStartMu.Unlock()
	}

	// 仅在某个应用首次进入唤醒态时扣减来源 IP 每分钟冷启动配额，避免单页面并发请求误扣
	if !alreadyWaking && cfg.ColdStartIPPerMin > 0 && clientIP != "" && !IsWhitelisted(clientIP) {
		if !allowIPColdStartPerMin(ctx, clientIP, cfg.ColdStartIPPerMin) {
			release()
			RecordAnomaly(ctx, clientIP, "cold_start_flood", 2)
			return noop, &BlockDecision{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "SEC_COLD_START_IP_LIMIT",
				Message:    "当前来源 IP 触发冷启动过于频繁，请稍后再试",
			}
		}
	}

	return release, nil
}

func allowIPColdStartPerMin(ctx context.Context, ip string, maxPerMin int) bool {
	if maxPerMin <= 0 || ip == "" {
		return true
	}
	bucket := time.Now().Unix() / 60
	if rc := redisclient.Default(); rc != nil {
		key := fmt.Sprintf("fnd:sec:cs:{%s}:%d", ip, bucket)
		rCtx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
		val, err := incrWithTTLScript.Run(rCtx, rc, []string{key}, 1, 70).Int64()
		cancel()
		if err == nil {
			return val <= int64(maxPerMin)
		}
	}

	now := time.Now()
	coldStartMu.Lock()
	defer coldStartMu.Unlock()
	if len(localColdIPMin) > 16384 {
		for k, v := range localColdIPMin {
			if now.After(v.expiresAt) {
				delete(localColdIPMin, k)
			}
		}
	}
	cur := localColdIPMin[ip]
	if now.After(cur.expiresAt) {
		cur = localCounter{count: 0, expiresAt: now.Add(time.Minute)}
	}
	cur.count++
	localColdIPMin[ip] = cur
	return cur.count <= int64(maxPerMin)
}
