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
func telAppLatKey(minUnix int64, appKey string) string {
	return fmt.Sprintf("fnd:tel:{m:%d}:lat:%s", minUnix, appKey)
}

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
	appLatKey := telAppLatKey(minUnix, appKey)
	pipe.LPush(ctx, appLatKey, strconv.FormatFloat(latencyMs, 'f', 2, 64))
	pipe.LTrim(ctx, appLatKey, 0, 199)
	pipe.Expire(ctx, appLatKey, redisTelemetryTTL)
	pipe.HIncrBy(ctx, appsKey, "status:"+appKey+":"+strconv.Itoa(status), 1)
	_, _ = pipe.Exec(ctx)
}

// appSnapshotFromRedis 返回指定应用的近窗口统计；应用键由已授权的 workspace/app 组合而成。
func appSnapshotFromRedis(wsSlug, appSlug string, minutes int) (AppAccessSnapshot, bool) {
	rdb := redisclient.Default()
	if rdb == nil {
		return AppAccessSnapshot{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	nowMin := time.Now().Truncate(time.Minute)
	startMin := nowMin.Add(-time.Duration(minutes-1) * time.Minute)
	appKey := wsSlug + "/" + appSlug
	type result struct {
		app *redis.MapStringStringCmd
		lat *redis.StringSliceCmd
	}
	results := make([]result, minutes)
	pipe := rdb.Pipeline()
	for i := 0; i < minutes; i++ {
		minUnix := startMin.Add(time.Duration(i) * time.Minute).Unix()
		results[i] = result{pipe.HGetAll(ctx, telAppsKey(minUnix)), pipe.LRange(ctx, telAppLatKey(minUnix, appKey), 0, 199)}
	}
	if _, err := pipe.Exec(ctx); err != nil && err != redis.Nil {
		return AppAccessSnapshot{}, false
	}
	out := AppAccessSnapshot{Workspace: wsSlug, App: appSlug, Series: make([]SeriesPoint, 0, minutes), StatusCodes: map[string]int64{}}
	var allLat []float64
	for i := 0; i < minutes; i++ {
		t := startMin.Add(time.Duration(i) * time.Minute)
		pt := SeriesPoint{Time: t.Format("15:04")}
		if fields, err := results[i].app.Result(); err == nil {
			prefix := appKey
			pt.Requests, _ = strconv.ParseInt(fields["req:"+prefix], 10, 64)
			pt.Errors, _ = strconv.ParseInt(fields["err:"+prefix], 10, 64)
			out.Requests += pt.Requests
			out.Errors += pt.Errors
			for field, raw := range fields {
				if strings.HasPrefix(field, "status:"+prefix+":") {
					v, _ := strconv.ParseInt(raw, 10, 64)
					out.StatusCodes[strings.TrimPrefix(field, "status:"+prefix+":")] += v
				}
			}
		}
		if raw, err := results[i].lat.Result(); err == nil {
			lats := make([]float64, 0, len(raw))
			for _, s := range raw {
				if v, e := strconv.ParseFloat(s, 64); e == nil {
					lats = append(lats, v)
				}
			}
			pt.P95Ms = calcP95(lats)
			allLat = append(allLat, lats...)
		}
		out.Series = append(out.Series, pt)
	}
	if out.Requests > 0 {
		out.ErrorRate = round1(float64(out.Errors) * 100 / float64(out.Requests))
	}
	var sum float64
	// 平均耗时从每分钟桶聚合字段读取，避免再存一份明细。
	for i := 0; i < minutes; i++ {
		if fields, err := results[i].app.Result(); err == nil {
			if v, e := strconv.ParseFloat(fields["ms:"+appKey], 64); e == nil {
				sum += v
			}
		}
	}
	if out.Requests > 0 {
		out.AvgMs = round1(sum / float64(out.Requests))
	}
	out.P95Ms = round1(calcP95(allLat))
	return out, true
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
