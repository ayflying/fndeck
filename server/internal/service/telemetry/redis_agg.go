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

// recordGatewayRequestRedis 将单次网关请求指标写入共享 Redis 分钟桶（带 Hash Tag 兼容 Redis Cluster）。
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
