package billing

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/alert"
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

// BlockReason 表示请求因欠费或触发每日资源上限被拦截时的结构化信息。
type BlockReason struct {
	HTTPStatus int    // 402（欠费）或 429（每日资源上限）
	Code       string // 例如 ACCOUNT_OVERDUE / DAILY_LIMIT_EXCEEDED:fn_invocations
	Message    string // 面向调用方的中文提示
}

// AppOwnerMeta 缓存应用的归属结算元数据，避免高频请求每次反复查表。
type AppOwnerMeta struct {
	AppID       int64
	WorkspaceID int64
	OwnerUserID int64
	PoolID      int64
	MemoryMB    int
	MinScale    int
	CachedAt    time.Time
}

// HourAppUsage 表示某个小时桶内单个应用的实时聚合用量（含归属上下文）。
type HourAppUsage struct {
	UserID      int64
	WorkspaceID int64
	AppID       int64
	PoolID      int64
	UsageMetrics
}

// AppCapacitySnapshot 记录单个应用按三大存储域拆分的当前实时占用字节数。
type AppCapacitySnapshot struct {
	DBBytes      int64 `json:"db_bytes"`
	StorageBytes int64 `json:"storage_bytes"`
	StaticBytes  int64 `json:"static_bytes"`
}

// TotalBytes 返回该应用三大存储域合计占用字节数（用于统一存储上限校验）。
func (c AppCapacitySnapshot) TotalBytes() int64 {
	return c.DBBytes + c.StorageBytes + c.StaticBytes
}

// TodayUsageSnapshot 返回今日累计用量（用于每日上限校验与控制台进度展示）。
type TodayUsageSnapshot struct {
	FnInvocations      int64   `json:"fn_invocations"`
	FnGBs              float64 `json:"fn_gbs"`
	FnEgressBytes      int64   `json:"fn_egress_bytes"`
	DBRU               int64   `json:"db_ru"`
	DBWU               int64   `json:"db_wu"`
	DBStorageBytes     int64   `json:"db_storage_bytes"`
	StorageUploadOps   int64   `json:"storage_upload_ops"`
	StorageDownloadOps int64   `json:"storage_download_ops"`
	StorageEgressBytes int64   `json:"storage_egress_bytes"`
	StaticRequests     int64   `json:"static_requests"`
	StaticEgressBytes  int64   `json:"static_egress_bytes"`
}

// Meter 负责高性能实时采集（Redis 优先、无 Redis 降级进程内存）以及欠费/每日上限拦截。
type Meter struct {
	mu sync.RWMutex
	// 无 Redis 时的进程内小时桶与日桶缓冲
	memHourly map[string]map[int64]*HourAppUsage // hourKey -> appID -> usage
	memDailyU map[string]map[int64]*TodayUsageSnapshot
	memDailyA map[string]map[int64]*TodayUsageSnapshot

	// 轻量短期缓存（5 秒 TTL），避免高并发请求反复穿透 PostgreSQL
	cacheMu       sync.RWMutex
	appMetaCache  map[int64]*AppOwnerMeta
	acctCache     map[int64]*cachedAccountState
	limitCache    map[string]*cachedLimitRule // "<userID>:<appID>"
	storageCache  map[int64]int64             // appID -> 最近一次采样的总存储字节数
	capacityCache map[int64]AppCapacitySnapshot
}

type cachedAccountState struct {
	status    string
	available int64 // balance + free_credit + credit_limit
	expiresAt time.Time
}

type cachedLimitRule struct {
	rec       *entity.BillingDailyLimits
	expiresAt time.Time
}

var (
	defaultMeterOnce sync.Once
	defaultMeter     *Meter
)

// DefaultMeter 返回全局唯一的计费实时采集器实例。
func DefaultMeter() *Meter {
	defaultMeterOnce.Do(func() {
		defaultMeter = NewMeter()
	})
	return defaultMeter
}

// NewMeter 创建独立计费采集器（单元测试可直接实例化，不污染全局状态）。
func NewMeter() *Meter {
	return &Meter{
		memHourly:     make(map[string]map[int64]*HourAppUsage),
		memDailyU:     make(map[string]map[int64]*TodayUsageSnapshot),
		memDailyA:     make(map[string]map[int64]*TodayUsageSnapshot),
		appMetaCache:  make(map[int64]*AppOwnerMeta),
		acctCache:     make(map[int64]*cachedAccountState),
		limitCache:    make(map[string]*cachedLimitRule),
		storageCache:  make(map[int64]int64),
		capacityCache: make(map[int64]AppCapacitySnapshot),
	}
}

// InvalidateUserCacheLocal 仅清理本进程内的账户状态与每日上限缓存（供远端广播回调使用，避免广播回环）。
func (m *Meter) InvalidateUserCacheLocal(userID int64) {
	m.cacheMu.Lock()
	delete(m.acctCache, userID)
	prefix := fmt.Sprintf("%d:", userID)
	for k := range m.limitCache {
		if strings.HasPrefix(k, prefix) {
			delete(m.limitCache, k)
		}
	}
	m.cacheMu.Unlock()
}

// InvalidateUserCache 在人工调账、解冻或修改每日上限后主动失效本机与全集群短期缓存，保证操作秒级生效。
func (m *Meter) InvalidateUserCache(userID int64) {
	m.InvalidateUserCacheLocal(userID)
	clusterbus.Publish(context.Background(), clusterbus.TopicBillingInvalidateUser, strconv.FormatInt(userID, 10))
}

// SetAppStorageBytes 更新后台巡检采样到的应用总存储占用字节数（兼容单测与历史调用）。
func (m *Meter) SetAppStorageBytes(appID, bytes int64) {
	if appID <= 0 || bytes < 0 {
		return
	}
	m.cacheMu.Lock()
	m.storageCache[appID] = bytes
	if cur, ok := m.capacityCache[appID]; !ok || cur.TotalBytes() == 0 {
		m.capacityCache[appID] = AppCapacitySnapshot{DBBytes: bytes}
	}
	m.cacheMu.Unlock()
}

// SetAppCapacity 更新应用分域存储容量缓存（数据库 + 云存储 + 前端静态托管），并同步刷新总存储缓存。
func (m *Meter) SetAppCapacity(appID int64, capSnap AppCapacitySnapshot) {
	if appID <= 0 {
		return
	}
	if capSnap.DBBytes < 0 {
		capSnap.DBBytes = 0
	}
	if capSnap.StorageBytes < 0 {
		capSnap.StorageBytes = 0
	}
	if capSnap.StaticBytes < 0 {
		capSnap.StaticBytes = 0
	}
	m.cacheMu.Lock()
	m.capacityCache[appID] = capSnap
	m.storageCache[appID] = capSnap.TotalBytes()
	m.cacheMu.Unlock()
}

// GetAppCapacity 获取应用最近一次采样到的分域存储容量快照。
func (m *Meter) GetAppCapacity(appID int64) AppCapacitySnapshot {
	m.cacheMu.RLock()
	capSnap, ok := m.capacityCache[appID]
	if !ok {
		capSnap = AppCapacitySnapshot{DBBytes: m.storageCache[appID]}
	}
	m.cacheMu.RUnlock()
	return capSnap
}

// GetAppStorageBytes 获取应用最近一次采样到的存储占用字节数。
func (m *Meter) GetAppStorageBytes(appID int64) int64 {
	m.cacheMu.RLock()
	v := m.storageCache[appID]
	m.cacheMu.RUnlock()
	return v
}

// PurgeAppCache 在应用销毁后清理该应用在计费采集器中的元数据与容量缓存，防止残留内存占用。
func (m *Meter) PurgeAppCache(appID int64) {
	if appID <= 0 {
		return
	}
	m.cacheMu.Lock()
	delete(m.appMetaCache, appID)
	delete(m.storageCache, appID)
	delete(m.capacityCache, appID)
	m.cacheMu.Unlock()
}

// ResolveAppOwnerMeta 查询并短期缓存应用的结算归属（所有者、工作空间、节点池与内存规格）。
func (m *Meter) ResolveAppOwnerMeta(ctx context.Context, appID int64) (*AppOwnerMeta, error) {
	now := time.Now()
	m.cacheMu.RLock()
	if hit, ok := m.appMetaCache[appID]; ok && now.Sub(hit.CachedAt) < 10*time.Second {
		m.cacheMu.RUnlock()
		return hit, nil
	}
	m.cacheMu.RUnlock()

	var appRec *entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Scan(&appRec); err != nil || appRec == nil {
		return nil, err
	}
	var ws *entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: appRec.WorkspaceId}).Scan(&ws); err != nil || ws == nil {
		return nil, err
	}
	memMB, minScale := ParseAppMemoryAndMinScale(appRec.ScaleConfigJson)
	meta := &AppOwnerMeta{
		AppID:       appRec.Id,
		WorkspaceID: ws.Id,
		OwnerUserID: ws.OwnerUserId,
		PoolID:      appRec.PoolId,
		MemoryMB:    memMB,
		MinScale:    minScale,
		CachedAt:    now,
	}
	m.cacheMu.Lock()
	m.appMetaCache[appID] = meta
	m.cacheMu.Unlock()
	return meta, nil
}

// RecordFunctionUsage 记录一次云函数调用的活跃用量（或常驻保活量）。
func (m *Meter) RecordFunctionUsage(ctx context.Context, meta *AppOwnerMeta, invocations int64, gbs, idleGBs float64, egressBytes int64) {
	if meta == nil || meta.AppID <= 0 || meta.OwnerUserID <= 0 {
		return
	}
	if !CurrentConfig().Enabled {
		return
	}
	m.recordDelta(ctx, time.Now(), meta, UsageMetrics{
		FnInvocations: invocations,
		FnGBs:         gbs,
		FnIdleGBs:     idleGBs,
		FnEgressBytes: egressBytes,
	})
}

// RecordDataUsage 记录一次内置数据层请求产生的 RU / WU 用量。
func (m *Meter) RecordDataUsage(ctx context.Context, appID, ru, wu int64) {
	if appID <= 0 || (ru <= 0 && wu <= 0) {
		return
	}
	if !CurrentConfig().Enabled {
		return
	}
	meta, err := m.ResolveAppOwnerMeta(ctx, appID)
	if err != nil || meta == nil {
		return
	}
	m.recordDelta(ctx, time.Now(), meta, UsageMetrics{
		DBRU: ru,
		DBWU: wu,
	})
}

// RecordStorageUpload 记录应用云存储上传请求次数（涵盖运行期 /data/v1/files 与控制台上传）。
func (m *Meter) RecordStorageUpload(ctx context.Context, appID, ops int64) {
	if appID <= 0 || ops <= 0 {
		return
	}
	if !CurrentConfig().Enabled {
		return
	}
	meta, err := m.ResolveAppOwnerMeta(ctx, appID)
	if err != nil || meta == nil {
		return
	}
	m.recordDelta(ctx, time.Now(), meta, UsageMetrics{
		StorageUploadOps: ops,
	})
}

// RecordStorageDownload 记录应用云存储下载请求次数与独立出网流量（涵盖公开/签名直链与运行期下载）。
func (m *Meter) RecordStorageDownload(ctx context.Context, appID, ops, egressBytes int64) {
	if appID <= 0 || (ops <= 0 && egressBytes <= 0) {
		return
	}
	if !CurrentConfig().Enabled {
		return
	}
	meta, err := m.ResolveAppOwnerMeta(ctx, appID)
	if err != nil || meta == nil {
		return
	}
	m.recordDelta(ctx, time.Now(), meta, UsageMetrics{
		StorageDownloadOps: ops,
		StorageEgressBytes: egressBytes,
	})
}

// RecordStaticUsage 记录前端静态网页托管的请求次数与独立出网流量（不再与云函数调用/流量混算）。
func (m *Meter) RecordStaticUsage(ctx context.Context, meta *AppOwnerMeta, requests, egressBytes int64) {
	if meta == nil || meta.AppID <= 0 || meta.OwnerUserID <= 0 || (requests <= 0 && egressBytes <= 0) {
		return
	}
	if !CurrentConfig().Enabled {
		return
	}
	m.recordDelta(ctx, time.Now(), meta, UsageMetrics{
		StaticRequests:    requests,
		StaticEgressBytes: egressBytes,
	})
}

func (m *Meter) recordDelta(ctx context.Context, now time.Time, meta *AppOwnerMeta, delta UsageMetrics) {
	if ctx == nil {
		ctx = context.Background()
	}
	hourKey := formatHourKey(now)
	dayKey := formatDayKey(now)

	if rdb := redisclient.Default(); rdb != nil {
		m.recordDeltaRedis(ctx, rdb, hourKey, dayKey, meta, delta)
		return
	}
	m.recordDeltaMemory(hourKey, dayKey, meta, delta)
}

func (m *Meter) recordDeltaMemory(hourKey, dayKey string, meta *AppOwnerMeta, delta UsageMetrics) {
	m.mu.Lock()
	defer m.mu.Unlock()

	hMap, ok := m.memHourly[hourKey]
	if !ok {
		hMap = make(map[int64]*HourAppUsage)
		m.memHourly[hourKey] = hMap
	}
	item, ok := hMap[meta.AppID]
	if !ok {
		item = &HourAppUsage{
			UserID:      meta.OwnerUserID,
			WorkspaceID: meta.WorkspaceID,
			AppID:       meta.AppID,
			PoolID:      meta.PoolID,
		}
		hMap[meta.AppID] = item
	}
	item.UserID = meta.OwnerUserID
	item.WorkspaceID = meta.WorkspaceID
	item.PoolID = meta.PoolID
	item.FnInvocations += delta.FnInvocations
	item.FnGBs += delta.FnGBs
	item.FnIdleGBs += delta.FnIdleGBs
	item.FnEgressBytes += delta.FnEgressBytes
	item.DBRU += delta.DBRU
	item.DBWU += delta.DBWU
	item.StorageUploadOps += delta.StorageUploadOps
	item.StorageDownloadOps += delta.StorageDownloadOps
	item.StorageEgressBytes += delta.StorageEgressBytes
	item.StaticRequests += delta.StaticRequests
	item.StaticEgressBytes += delta.StaticEgressBytes

	addDaily := func(bucket map[string]map[int64]*TodayUsageSnapshot, id int64) {
		dMap, exists := bucket[dayKey]
		if !exists {
			dMap = make(map[int64]*TodayUsageSnapshot)
			bucket[dayKey] = dMap
		}
		cur, exists := dMap[id]
		if !exists {
			cur = &TodayUsageSnapshot{}
			dMap[id] = cur
		}
		cur.FnInvocations += delta.FnInvocations
		cur.FnGBs += delta.FnGBs
		cur.FnEgressBytes += delta.FnEgressBytes
		cur.DBRU += delta.DBRU
		cur.DBWU += delta.DBWU
		cur.StorageUploadOps += delta.StorageUploadOps
		cur.StorageDownloadOps += delta.StorageDownloadOps
		cur.StorageEgressBytes += delta.StorageEgressBytes
		cur.StaticRequests += delta.StaticRequests
		cur.StaticEgressBytes += delta.StaticEgressBytes
	}
	addDaily(m.memDailyU, meta.OwnerUserID)
	addDaily(m.memDailyA, meta.AppID)

	// 清理超过 3 天前的旧内存桶，防止单机长跑内存膨胀
	if len(m.memHourly) > 72 {
		cutoff := formatHourKey(time.Now().Add(-72 * time.Hour))
		for k := range m.memHourly {
			if k < cutoff {
				delete(m.memHourly, k)
			}
		}
	}
	if len(m.memDailyU) > 3 {
		cutoff := formatDayKey(time.Now().AddDate(0, 0, -2))
		for k := range m.memDailyU {
			if k < cutoff {
				delete(m.memDailyU, k)
			}
		}
		for k := range m.memDailyA {
			if k < cutoff {
				delete(m.memDailyA, k)
			}
		}
	}
}

func (m *Meter) recordDeltaRedis(ctx context.Context, rdb redis.UniversalClient, hourKey, dayKey string, meta *AppOwnerMeta, delta UsageMetrics) {
	// 注意 Redis Cluster 兼容性：同槽位不跨片打包，分别执行普通单键 Pipeline
	hSetKey := fmt.Sprintf("fnd:bill:hset:%s", hourKey)
	hAppKey := fmt.Sprintf("fnd:bill:h:%s:app:%d", hourKey, meta.AppID)
	dUserKey := fmt.Sprintf("fnd:bill:d:%s:u:%d", dayKey, meta.OwnerUserID)
	dAppKey := fmt.Sprintf("fnd:bill:d:%s:app:%d", dayKey, meta.AppID)

	pipe := rdb.Pipeline()
	pipe.SAdd(ctx, hSetKey, meta.AppID)
	pipe.Expire(ctx, hSetKey, 48*time.Hour)

	pipe.HSet(ctx, hAppKey,
		"user_id", meta.OwnerUserID,
		"workspace_id", meta.WorkspaceID,
		"pool_id", meta.PoolID,
	)
	if delta.FnInvocations != 0 {
		pipe.HIncrBy(ctx, hAppKey, "fn_invocations", delta.FnInvocations)
		pipe.HIncrBy(ctx, dUserKey, "fn_invocations", delta.FnInvocations)
		pipe.HIncrBy(ctx, dAppKey, "fn_invocations", delta.FnInvocations)
	}
	if delta.FnGBs != 0 {
		pipe.HIncrByFloat(ctx, hAppKey, "fn_gbs", delta.FnGBs)
		pipe.HIncrByFloat(ctx, dUserKey, "fn_gbs", delta.FnGBs)
		pipe.HIncrByFloat(ctx, dAppKey, "fn_gbs", delta.FnGBs)
	}
	if delta.FnIdleGBs != 0 {
		pipe.HIncrByFloat(ctx, hAppKey, "fn_idle_gbs", delta.FnIdleGBs)
	}
	if delta.FnEgressBytes != 0 {
		pipe.HIncrBy(ctx, hAppKey, "fn_egress_bytes", delta.FnEgressBytes)
		pipe.HIncrBy(ctx, dUserKey, "fn_egress_bytes", delta.FnEgressBytes)
		pipe.HIncrBy(ctx, dAppKey, "fn_egress_bytes", delta.FnEgressBytes)
	}
	if delta.DBRU != 0 {
		pipe.HIncrBy(ctx, hAppKey, "db_ru", delta.DBRU)
		pipe.HIncrBy(ctx, dUserKey, "db_ru", delta.DBRU)
		pipe.HIncrBy(ctx, dAppKey, "db_ru", delta.DBRU)
	}
	if delta.DBWU != 0 {
		pipe.HIncrBy(ctx, hAppKey, "db_wu", delta.DBWU)
		pipe.HIncrBy(ctx, dUserKey, "db_wu", delta.DBWU)
		pipe.HIncrBy(ctx, dAppKey, "db_wu", delta.DBWU)
	}
	if delta.StorageUploadOps != 0 {
		pipe.HIncrBy(ctx, hAppKey, "storage_upload_ops", delta.StorageUploadOps)
		pipe.HIncrBy(ctx, dUserKey, "storage_upload_ops", delta.StorageUploadOps)
		pipe.HIncrBy(ctx, dAppKey, "storage_upload_ops", delta.StorageUploadOps)
	}
	if delta.StorageDownloadOps != 0 {
		pipe.HIncrBy(ctx, hAppKey, "storage_download_ops", delta.StorageDownloadOps)
		pipe.HIncrBy(ctx, dUserKey, "storage_download_ops", delta.StorageDownloadOps)
		pipe.HIncrBy(ctx, dAppKey, "storage_download_ops", delta.StorageDownloadOps)
	}
	if delta.StorageEgressBytes != 0 {
		pipe.HIncrBy(ctx, hAppKey, "storage_egress_bytes", delta.StorageEgressBytes)
		pipe.HIncrBy(ctx, dUserKey, "storage_egress_bytes", delta.StorageEgressBytes)
		pipe.HIncrBy(ctx, dAppKey, "storage_egress_bytes", delta.StorageEgressBytes)
	}
	if delta.StaticRequests != 0 {
		pipe.HIncrBy(ctx, hAppKey, "static_requests", delta.StaticRequests)
		pipe.HIncrBy(ctx, dUserKey, "static_requests", delta.StaticRequests)
		pipe.HIncrBy(ctx, dAppKey, "static_requests", delta.StaticRequests)
	}
	if delta.StaticEgressBytes != 0 {
		pipe.HIncrBy(ctx, hAppKey, "static_egress_bytes", delta.StaticEgressBytes)
		pipe.HIncrBy(ctx, dUserKey, "static_egress_bytes", delta.StaticEgressBytes)
		pipe.HIncrBy(ctx, dAppKey, "static_egress_bytes", delta.StaticEgressBytes)
	}
	pipe.Expire(ctx, hAppKey, 48*time.Hour)
	pipe.Expire(ctx, dUserKey, 48*time.Hour)
	pipe.Expire(ctx, dAppKey, 48*time.Hour)
	_, _ = pipe.Exec(ctx)
}

// SnapshotHourUsages 读取指定整点小时桶内全部有活动的各应用实时用量快照（供小时结算与实时预估使用）。
func (m *Meter) SnapshotHourUsages(ctx context.Context, hourBucket time.Time) []*HourAppUsage {
	if ctx == nil {
		ctx = context.Background()
	}
	hourKey := formatHourKey(hourBucket)
	if rdb := redisclient.Default(); rdb != nil {
		return m.snapshotHourRedis(ctx, rdb, hourKey)
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	hMap := m.memHourly[hourKey]
	if len(hMap) == 0 {
		return nil
	}
	out := make([]*HourAppUsage, 0, len(hMap))
	for _, item := range hMap {
		cp := *item
		out = append(out, &cp)
	}
	return out
}

func (m *Meter) snapshotHourRedis(ctx context.Context, rdb redis.UniversalClient, hourKey string) []*HourAppUsage {
	hSetKey := fmt.Sprintf("fnd:bill:hset:%s", hourKey)
	members, err := rdb.SMembers(ctx, hSetKey).Result()
	if err != nil || len(members) == 0 {
		return nil
	}
	out := make([]*HourAppUsage, 0, len(members))
	for _, rawID := range members {
		appID, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || appID <= 0 {
			continue
		}
		hAppKey := fmt.Sprintf("fnd:bill:h:%s:app:%d", hourKey, appID)
		vals, err := rdb.HGetAll(ctx, hAppKey).Result()
		if err != nil || len(vals) == 0 {
			continue
		}
		item := &HourAppUsage{
			UserID:      parseInt64(vals["user_id"]),
			WorkspaceID: parseInt64(vals["workspace_id"]),
			AppID:       appID,
			PoolID:      parseInt64(vals["pool_id"]),
			UsageMetrics: UsageMetrics{
				FnInvocations:      parseInt64(vals["fn_invocations"]),
				FnGBs:              parseFloat64(vals["fn_gbs"]),
				FnIdleGBs:          parseFloat64(vals["fn_idle_gbs"]),
				FnEgressBytes:      parseInt64(vals["fn_egress_bytes"]),
				DBRU:               parseInt64(vals["db_ru"]),
				DBWU:               parseInt64(vals["db_wu"]),
				StorageUploadOps:   parseInt64(vals["storage_upload_ops"]),
				StorageDownloadOps: parseInt64(vals["storage_download_ops"]),
				StorageEgressBytes: parseInt64(vals["storage_egress_bytes"]),
				StaticRequests:     parseInt64(vals["static_requests"]),
				StaticEgressBytes:  parseInt64(vals["static_egress_bytes"]),
			},
		}
		out = append(out, item)
	}
	return out
}

// GetTodayUsage 读取指定个人账号（appID=0）或单个应用的今日实时累计用量。
func (m *Meter) GetTodayUsage(ctx context.Context, userID, appID int64) TodayUsageSnapshot {
	if ctx == nil {
		ctx = context.Background()
	}
	dayKey := formatDayKey(time.Now())
	var snap TodayUsageSnapshot
	if rdb := redisclient.Default(); rdb != nil {
		key := fmt.Sprintf("fnd:bill:d:%s:u:%d", dayKey, userID)
		if appID > 0 {
			key = fmt.Sprintf("fnd:bill:d:%s:app:%d", dayKey, appID)
		}
		if vals, err := rdb.HGetAll(ctx, key).Result(); err == nil && len(vals) > 0 {
			snap.FnInvocations = parseInt64(vals["fn_invocations"])
			snap.FnGBs = parseFloat64(vals["fn_gbs"])
			snap.FnEgressBytes = parseInt64(vals["fn_egress_bytes"])
			snap.DBRU = parseInt64(vals["db_ru"])
			snap.DBWU = parseInt64(vals["db_wu"])
			snap.StorageUploadOps = parseInt64(vals["storage_upload_ops"])
			snap.StorageDownloadOps = parseInt64(vals["storage_download_ops"])
			snap.StorageEgressBytes = parseInt64(vals["storage_egress_bytes"])
			snap.StaticRequests = parseInt64(vals["static_requests"])
			snap.StaticEgressBytes = parseInt64(vals["static_egress_bytes"])
		}
	} else {
		m.mu.RLock()
		if appID > 0 {
			if dMap, ok := m.memDailyA[dayKey]; ok && dMap[appID] != nil {
				snap = *dMap[appID]
			}
		} else {
			if dMap, ok := m.memDailyU[dayKey]; ok && dMap[userID] != nil {
				snap = *dMap[userID]
			}
		}
		m.mu.RUnlock()
	}

	if appID > 0 {
		snap.DBStorageBytes = m.GetAppStorageBytes(appID)
	} else if userID > 0 {
		snap.DBStorageBytes = m.sumUserStorageBytes(ctx, userID)
	}
	return snap
}

func (m *Meter) sumUserStorageBytes(ctx context.Context, userID int64) int64 {
	// 从缓存的 appStorage 中按工作空间归属快速累加
	var wsList []*entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{OwnerUserId: userID}).Scan(&wsList); err != nil || len(wsList) == 0 {
		return 0
	}
	wsIDs := make([]int64, 0, len(wsList))
	for _, ws := range wsList {
		wsIDs = append(wsIDs, ws.Id)
	}
	var apps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).WhereIn(dao.Apps.Columns().WorkspaceId, wsIDs).Scan(&apps); err != nil {
		return 0
	}
	var total int64
	m.cacheMu.RLock()
	for _, a := range apps {
		total += m.storageCache[a.Id]
	}
	m.cacheMu.RUnlock()
	return total
}

// CheckAllowed 在网关或数据层代理入口执行欠费拦截与每日资源上限防刷校验。
// 返回 nil 表示放行；返回非 nil 时调用方直接按 BlockReason.HTTPStatus 拒绝请求。
func (m *Meter) CheckAllowed(ctx context.Context, ownerUserID, appID int64, kind string) *BlockReason {
	cfg := CurrentConfig()
	if !cfg.Enabled || ownerUserID <= 0 {
		return nil
	}

	// 1. 强制欠费拦截模式检查（带 5 秒缓存）
	if cfg.EnforceMode == EnforceModeEnforce {
		st := m.getCachedAccountState(ctx, ownerUserID)
		if st != nil {
			if st.status == AccountStatusFrozen {
				return &BlockReason{
					HTTPStatus: http.StatusPaymentRequired,
					Code:       "ACCOUNT_FROZEN",
					Message:    "该应用所属计费账户已被冻结，请联系平台管理员处理",
				}
			}
			if st.status == AccountStatusOverdue || st.available <= 0 {
				return &BlockReason{
					HTTPStatus: http.StatusPaymentRequired,
					Code:       "ACCOUNT_OVERDUE",
					Message:    "该应用所属计费账户余额不足，服务已暂停，请补充额度后恢复",
				}
			}
		}
	}

	// 2. 每日资源上限防刷校验（先校验应用级上限，再校验个人账号级全局上限）
	if appID > 0 {
		if rule := m.getCachedDailyLimit(ctx, ownerUserID, appID); rule != nil && rule.Enabled {
			usage := m.GetTodayUsage(ctx, ownerUserID, appID)
			if reason := checkRuleAgainstUsage(rule, usage, kind, "应用"); reason != nil {
				alert.DispatchAsync(alert.EventPayload{
					UserID:     ownerUserID,
					EventType:  alert.EventBillingLimitExceeded,
					Severity:   alert.SeverityWarning,
					Title:      fmt.Sprintf("应用 #%d 触发按量计费每日资源上限", appID),
					Content:    reason.Message,
					ResourceID: fmt.Sprintf("app:%d:%s", appID, reason.Code),
				})
				return reason
			}
		}
	}
	if rule := m.getCachedDailyLimit(ctx, ownerUserID, 0); rule != nil && rule.Enabled {
		usage := m.GetTodayUsage(ctx, ownerUserID, 0)
		if reason := checkRuleAgainstUsage(rule, usage, kind, "个人账号"); reason != nil {
			alert.DispatchAsync(alert.EventPayload{
				UserID:     ownerUserID,
				EventType:  alert.EventBillingLimitExceeded,
				Severity:   alert.SeverityWarning,
				Title:      "个人账号触发按量计费全局每日上限",
				Content:    reason.Message,
				ResourceID: fmt.Sprintf("user:%d:%s", ownerUserID, reason.Code),
			})
			return reason
		}
	}
	return nil
}

// CheckDailyRule 純函数版本，便于单元测试直接验证各维度每日资源上限独立停用逻辑。
func CheckDailyRule(rule *entity.BillingDailyLimits, usage TodayUsageSnapshot, kind string) *BlockReason {
	return checkRuleAgainstUsage(rule, usage, kind, "测试")
}

func checkRuleAgainstUsage(rule *entity.BillingDailyLimits, usage TodayUsageSnapshot, kind, scopeLabel string) *BlockReason {
	if rule == nil || !rule.Enabled {
		return nil
	}
	switch kind {
	case CheckKindFunction:
		if rule.MaxDailyInvocations > 0 && usage.FnInvocations >= rule.MaxDailyInvocations {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "DAILY_LIMIT_EXCEEDED:fn_invocations",
				Message:    fmt.Sprintf("已达到%s今日云函数调用次数上限（%d 次），次日零点自动重置", scopeLabel, rule.MaxDailyInvocations),
			}
		}
		if rule.MaxDailyGbs > 0 && usage.FnGBs >= rule.MaxDailyGbs {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "DAILY_LIMIT_EXCEEDED:fn_gbs",
				Message:    fmt.Sprintf("已达到%s今日云函数资源使用量上限（%.2f GBs），次日零点自动重置", scopeLabel, rule.MaxDailyGbs),
			}
		}
		totalEgress := usage.FnEgressBytes + usage.StorageEgressBytes + usage.StaticEgressBytes
		if rule.MaxDailyEgressMb > 0 && totalEgress >= rule.MaxDailyEgressMb*1024*1024 {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "DAILY_LIMIT_EXCEEDED:fn_egress",
				Message:    fmt.Sprintf("已达到%s今日出网流量上限（%d MB），次日零点自动重置", scopeLabel, rule.MaxDailyEgressMb),
			}
		}
	case CheckKindDataRead:
		if rule.MaxDailyRu > 0 && usage.DBRU >= rule.MaxDailyRu {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "DAILY_LIMIT_EXCEEDED:db_ru",
				Message:    fmt.Sprintf("已达到%s今日数据层读操作上限（%d RU），次日零点自动重置", scopeLabel, rule.MaxDailyRu),
			}
		}
	case CheckKindDataWrite:
		if rule.MaxDailyWu > 0 && usage.DBWU >= rule.MaxDailyWu {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "DAILY_LIMIT_EXCEEDED:db_wu",
				Message:    fmt.Sprintf("已达到%s今日数据层写操作上限（%d WU），次日零点自动重置", scopeLabel, rule.MaxDailyWu),
			}
		}
		if rule.MaxStorageMb > 0 && usage.DBStorageBytes >= rule.MaxStorageMb*1024*1024 {
			return &BlockReason{
				HTTPStatus: http.StatusTooManyRequests,
				Code:       "STORAGE_LIMIT_EXCEEDED:db_storage",
				Message:    fmt.Sprintf("已达到%s数据层累计存储容量上限（%d MB），清理数据释放空间后自动恢复", scopeLabel, rule.MaxStorageMb),
			}
		}
	}
	return nil
}

func (m *Meter) getCachedAccountState(ctx context.Context, userID int64) *cachedAccountState {
	now := time.Now()
	m.cacheMu.RLock()
	if hit, ok := m.acctCache[userID]; ok && now.Before(hit.expiresAt) {
		m.cacheMu.RUnlock()
		return hit
	}
	m.cacheMu.RUnlock()

	var rec *entity.UserBillingAccounts
	if err := dao.UserBillingAccounts.Ctx(ctx).Where(do.UserBillingAccounts{UserId: userID}).Scan(&rec); err != nil {
		return nil
	}
	st := &cachedAccountState{
		status:    AccountStatusActive,
		available: CurrentConfig().InitialFreeCreditMicro,
		expiresAt: now.Add(5 * time.Second),
	}
	if rec != nil {
		st.status = rec.Status
		st.available = rec.BalanceMicro + rec.FreeCreditMicro + rec.CreditLimitMicro
	}
	m.cacheMu.Lock()
	m.acctCache[userID] = st
	m.cacheMu.Unlock()
	return st
}

func (m *Meter) getCachedDailyLimit(ctx context.Context, userID, appID int64) *entity.BillingDailyLimits {
	key := fmt.Sprintf("%d:%d", userID, appID)
	now := time.Now()
	m.cacheMu.RLock()
	if hit, ok := m.limitCache[key]; ok && now.Before(hit.expiresAt) {
		m.cacheMu.RUnlock()
		return hit.rec
	}
	m.cacheMu.RUnlock()

	var rec *entity.BillingDailyLimits
	_ = dao.BillingDailyLimits.Ctx(ctx).Where(do.BillingDailyLimits{
		UserId: userID,
		AppId:  appID,
	}).Scan(&rec)

	m.cacheMu.Lock()
	m.limitCache[key] = &cachedLimitRule{
		rec:       rec,
		expiresAt: now.Add(5 * time.Second),
	}
	m.cacheMu.Unlock()
	return rec
}

func formatHourKey(t time.Time) string {
	return t.Truncate(time.Hour).Format("2006010215")
}

func formatDayKey(t time.Time) string {
	return t.Format("20060102")
}

func parseInt64(s string) int64 {
	v, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return v
}

func parseFloat64(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}
