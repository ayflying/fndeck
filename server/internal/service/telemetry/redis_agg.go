package telemetry

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

const redisTelemetryTTL = 90 * time.Minute

func telSumKey(minUnix int64) string  { return fmt.Sprintf("fnd:tel:{m:%d}:sum", minUnix) }
func telLatKey(minUnix int64) string  { return fmt.Sprintf("fnd:tel:{m:%d}:lat", minUnix) }
func telAppsKey(minUnix int64) string { return fmt.Sprintf("fnd:tel:{m:%d}:apps", minUnix) }

// redisMinuteDelta 在进程内按 (minuteUnix, workspace/app) 预聚合增量，由后台定时打包刷写 Redis。
type redisMinuteDelta struct {
	minUnix   int64
	workspace string
	app       string
	requests  int64
	errors    int64
	sumMs     float64
	latencies []float64
}

func (m *Manager) stageRedisDeltaLocked(minUnix int64, wsSlug, appSlug string, reqDelta, errDelta int64, sumMs float64, lats []float64) {
	if reqDelta <= 0 {
		return
	}
	if m.pendingRedisDeltas == nil {
		m.pendingRedisDeltas = make(map[string]*redisMinuteDelta)
	}
	key := fmt.Sprintf("%d:%s/%s", minUnix, wsSlug, appSlug)
	cur, ok := m.pendingRedisDeltas[key]
	if !ok {
		cur = &redisMinuteDelta{
			minUnix:   minUnix,
			workspace: wsSlug,
			app:       appSlug,
		}
		m.pendingRedisDeltas[key] = cur
	}
	cur.requests += reqDelta
	cur.errors += errDelta
	cur.sumMs += sumMs
	for _, lat := range lats {
		if len(cur.latencies) < 64 {
			cur.latencies = append(cur.latencies, lat)
		}
	}
}

// flushRedisDeltas 将本地分钟级预聚合增量一次性打包通过 Redis Pipeline 刷入共享分钟桶。
func (m *Manager) flushRedisDeltas() {
	rdb := redisclient.Default()
	if rdb == nil {
		m.mu.Lock()
		m.pendingRedisDeltas = nil
		m.mu.Unlock()
		return
	}
	m.mu.Lock()
	if len(m.pendingRedisDeltas) == 0 {
		m.mu.Unlock()
		return
	}
	batch := m.pendingRedisDeltas
	m.pendingRedisDeltas = nil
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()
	pipe := rdb.Pipeline()
	for _, d := range batch {
		sumKey := telSumKey(d.minUnix)
		latKey := telLatKey(d.minUnix)
		appsKey := telAppsKey(d.minUnix)
		appKey := d.workspace + "/" + d.app

		pipe.HIncrBy(ctx, sumKey, "requests", d.requests)
		if d.errors > 0 {
			pipe.HIncrBy(ctx, sumKey, "errors", d.errors)
		}
		pipe.Expire(ctx, sumKey, redisTelemetryTTL)

		if len(d.latencies) > 0 {
			vals := make([]any, 0, len(d.latencies))
			for _, lat := range d.latencies {
				vals = append(vals, strconv.FormatFloat(lat, 'f', 2, 64))
			}
			pipe.LPush(ctx, latKey, vals...)
			pipe.LTrim(ctx, latKey, 0, 199)
			pipe.Expire(ctx, latKey, redisTelemetryTTL)
		}

		pipe.HIncrBy(ctx, appsKey, "req:"+appKey, d.requests)
		if d.errors > 0 {
			pipe.HIncrBy(ctx, appsKey, "err:"+appKey, d.errors)
		}
		pipe.HIncrByFloat(ctx, appsKey, "ms:"+appKey, d.sumMs)
		pipe.Expire(ctx, appsKey, redisTelemetryTTL)
	}
	_, _ = pipe.Exec(ctx)
}

// recordGatewayRequestRedis 将单次网关请求指标写入共享 Redis 分钟桶（兼容单测直调）。
// 采用独立短超时上下文，Redis 抖动时静默降级不阻塞业务流量。
func recordGatewayRequestRedis(minUnix int64, wsSlug, appSlug string, status int, latencyMs float64) {
	rdb := redisclient.Default()
	if rdb == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()

	sumKey := telSumKey(minUnix)
	latKey := telLatKey(minUnix)
	appsKey := telAppsKey(minUnix)
	appKey := wsSlug + "/" + appSlug

	pipe := rdb.Pipeline()
	pipe.HIncrBy(ctx, sumKey, "requests", 1)
	if status >= 400 {
		pipe.HIncrBy(ctx, sumKey, "errors", 1)
	}
	pipe.Expire(ctx, sumKey, redisTelemetryTTL)

	pipe.LPush(ctx, latKey, strconv.FormatFloat(latencyMs, 'f', 2, 64))
	pipe.LTrim(ctx, latKey, 0, 199)
	pipe.Expire(ctx, latKey, redisTelemetryTTL)

	pipe.HIncrBy(ctx, appsKey, "req:"+appKey, 1)
	if status >= 400 {
		pipe.HIncrBy(ctx, appsKey, "err:"+appKey, 1)
	}
	pipe.HIncrByFloat(ctx, appsKey, "ms:"+appKey, latencyMs)
	pipe.Expire(ctx, appsKey, redisTelemetryTTL)
	_, _ = pipe.Exec(ctx)
}

// snapshotFromRedis 从共享 Redis 聚合近 minutes 分钟的全集群网关流量指标；未启用 Redis 或查询失败时返回 false。
func snapshotFromRedis(minutes int) (DashboardSnapshot, bool) {
	rdb := redisclient.Default()
	if rdb == nil {
		return DashboardSnapshot{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	nowMin := time.Now().Truncate(time.Minute)
	startMin := nowMin.Add(-time.Duration(minutes-1) * time.Minute)

	sumCmds := make([]*redis.MapStringStringCmd, minutes)
	latCmds := make([]*redis.StringSliceCmd, minutes)
	appCmds := make([]*redis.MapStringStringCmd, minutes)

	pipe := rdb.Pipeline()
	for i := 0; i < minutes; i++ {
		minUnix := startMin.Add(time.Duration(i) * time.Minute).Unix()
		sumCmds[i] = pipe.HGetAll(ctx, telSumKey(minUnix))
		latCmds[i] = pipe.LRange(ctx, telLatKey(minUnix), 0, 199)
		appCmds[i] = pipe.HGetAll(ctx, telAppsKey(minUnix))
	}
	if _, err := pipe.Exec(ctx); err != nil && err != redis.Nil {
		return DashboardSnapshot{}, false
	}

	var (
		totalReq  int64
		totalErr  int64
		allLat    []float64
		appAggMap = make(map[string]*appBucket)
		series    = make([]SeriesPoint, 0, minutes)
	)
	for i := 0; i < minutes; i++ {
		t := startMin.Add(time.Duration(i) * time.Minute)
		pt := SeriesPoint{Time: t.Format("15:04")}

		if sumMap, err := sumCmds[i].Result(); err == nil && len(sumMap) > 0 {
			pt.Requests, _ = strconv.ParseInt(sumMap["requests"], 10, 64)
			pt.Errors, _ = strconv.ParseInt(sumMap["errors"], 10, 64)
			totalReq += pt.Requests
			totalErr += pt.Errors
		}
		if rawLats, err := latCmds[i].Result(); err == nil && len(rawLats) > 0 {
			lats := make([]float64, 0, len(rawLats))
			for _, s := range rawLats {
				if v, pErr := strconv.ParseFloat(s, 64); pErr == nil {
					lats = append(lats, v)
				}
			}
			pt.P95Ms = calcP95(lats)
			allLat = append(allLat, lats...)
		}
		if appMap, err := appCmds[i].Result(); err == nil && len(appMap) > 0 {
			for field, rawVal := range appMap {
				idx := strings.IndexByte(field, ':')
				if idx <= 0 {
					continue
				}
				kind := field[:idx]
				appKey := field[idx+1:]
				wsSlug, appSlug, ok := strings.Cut(appKey, "/")
				if !ok {
					continue
				}
				agg, exists := appAggMap[appKey]
				if !exists {
					agg = &appBucket{workspace: wsSlug, app: appSlug}
					appAggMap[appKey] = agg
				}
				switch kind {
				case "req":
					v, _ := strconv.ParseInt(rawVal, 10, 64)
					agg.requests += v
				case "err":
					v, _ := strconv.ParseInt(rawVal, 10, 64)
					agg.errors += v
				case "ms":
					v, _ := strconv.ParseFloat(rawVal, 64)
					agg.sumMs += v
				}
			}
		}
		series = append(series, pt)
	}

	topApps := make([]AppTrafficStat, 0, len(appAggMap))
	for _, ab := range appAggMap {
		avg := 0.0
		if ab.requests > 0 {
			avg = ab.sumMs / float64(ab.requests)
		}
		topApps = append(topApps, AppTrafficStat{
			Workspace: ab.workspace,
			App:       ab.app,
			Requests:  ab.requests,
			Errors:    ab.errors,
			AvgMs:     round1(avg),
		})
	}
	sort.Slice(topApps, func(i, j int) bool {
		if topApps[i].Requests != topApps[j].Requests {
			return topApps[i].Requests > topApps[j].Requests
		}
		return topApps[i].Errors > topApps[j].Errors
	})
	if len(topApps) > 10 {
		topApps = topApps[:10]
	}

	errRate := 0.0
	if totalReq > 0 {
		errRate = round1(float64(totalErr) * 100.0 / float64(totalReq))
	}
	return DashboardSnapshot{
		TotalRequests: totalReq,
		TotalErrors:   totalErr,
		ErrorRate:     errRate,
		P95Ms:         round1(calcP95(allLat)),
		Series:        series,
		TopApps:       topApps,
	}, true
}
