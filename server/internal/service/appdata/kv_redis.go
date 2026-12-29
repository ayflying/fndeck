package appdata

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/redis/go-redis/v9"

	v1 "github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/service/datapool"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

const (
	// kvReconcileCooldown 同一应用容量计数触顶触发校准的最小冷却间隔，防止高频回退 SCAN。
	kvReconcileCooldown = 60 * time.Second
)

// redisKVEnvelope 在 Redis 中存储原始 JSON 值、单调递增版本号与最近更新时间，TTL 由 Redis 原生维护。
type redisKVEnvelope struct {
	Value     json.RawMessage `json:"v"`
	UpdatedAt string          `json:"u"`
	Version   int64           `json:"ver,omitempty"`
}

// redisKVStore 是基于 Redis / Valkey / Redis Cluster 的高速可扩容 KV 存储后端。
// 设计要点：
//  1. 键名与同槽位容量元键统一携带 Hash Tag `{app:<app_id>}`，保证同一应用的全部键落入相同 Cluster 槽位；
//  2. 写入/局部合并/原子增减/安全删除全部通过极短 O(1) Lua（EVALSHA 缓存）1 次 RTT 原子完成，
//     彻底移除旧版每次建新键全量 SCAN 与 1 万键硬封顶；
//  3. 容量上限按应用总字节数计量，仅在计数触顶且超出冷却期时执行一次低频校准以回收 TTL 自然过期误差。
type redisKVStore struct {
	client          redis.UniversalClient
	skipDataPool    bool // 仅用于单元测试直连指定测试 Redis 实例，绕过全局 PG 数据池查找
	reconcileMu     sync.Mutex
	lastReconcileAt map[int64]time.Time
}

func newRedisKVStore(client redis.UniversalClient) KVStore {
	return &redisKVStore{
		client:          client,
		lastReconcileAt: make(map[int64]time.Time),
	}
}

// NewDirectRedisKVStore 基于已指定的 Redis 客户端构造无 Hub DAO 依赖的 KVStore，
// 供 Agent 本地就近数据代理直接复用与 Hub 完全一致的 O(1) Lua 原子 KV 逻辑。
func NewDirectRedisKVStore(client redis.UniversalClient) KVStore {
	return &redisKVStore{
		client:          client,
		skipDataPool:    true,
		lastReconcileAt: make(map[int64]time.Time),
	}
}

// clientFor 优先路由至应用绑定的独立 Redis 数据节点（或平台默认 Redis 数据池），
// 实现用户 KV 与 Hub 系统 Redis 的彻底物理隔离；未配置数据池时兼容回落系统 Redis。
func (r *redisKVStore) clientFor(ctx context.Context, appID int64) redis.UniversalClient {
	if !r.skipDataPool {
		if rc := datapool.ResolveRedisClientForApp(ctx, appID); rc != nil {
			return rc
		}
	}
	return r.client
}

func (r *redisKVStore) Backend() string {
	return KVBackendRedis
}

func redisKVPrefix(appID int64) string {
	return fmt.Sprintf("fnd:kv:{app:%d}:", appID)
}

func redisKVKey(appID int64, key string) string {
	return redisKVPrefix(appID) + key
}

// redisKVBytesMetaKey 返回与数据键同 Cluster 槽位（相同 Hash Tag `{app:<id>}`）但前缀隔离的字节容量计数键，
// 既允许 Lua 脚本单次 RTT 原子读写两键，又绝不会混入 fnd:kv:{app:<id>}:* 的 List 扫描结果。
func redisKVBytesMetaKey(appID int64) string {
	return fmt.Sprintf("fnd:kvmeta:{app:%d}:bytes", appID)
}

func (r *redisKVStore) Get(ctx context.Context, appID int64, key string) (*v1.KVItem, error) {
	rc := r.clientFor(ctx, appID)
	fullKey := redisKVKey(appID, key)
	pipe := rc.Pipeline()
	getCmd := pipe.Get(ctx, fullKey)
	ttlCmd := pipe.PTTL(ctx, fullKey)
	_, err := pipe.Exec(ctx)
	if err != nil && err != redis.Nil {
		return nil, gerror.Wrap(err, "从 Redis 读取 KV 失败")
	}
	raw, getErr := getCmd.Bytes()
	if getErr == redis.Nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "指定的键不存在或已过期")
	}
	if getErr != nil {
		return nil, gerror.Wrap(getErr, "读取 Redis KV 内容失败")
	}
	item := decodeRedisKVItem(key, raw, ttlCmd.Val())
	return &item, nil
}

func (r *redisKVStore) Put(ctx context.Context, appID int64, key string, val json.RawMessage, ttlSec int) (*v1.KVItem, error) {
	return r.PutWithOpts(ctx, appID, key, val, KVPutOptions{TTLSeconds: ttlSec})
}

func (r *redisKVStore) PutWithOpts(ctx context.Context, appID int64, key string, val json.RawMessage, opts KVPutOptions) (*v1.KVItem, error) {
	if err := validateKVPayload(val); err != nil {
		return nil, err
	}
	rc := r.clientFor(ctx, appID)
	fullKey := redisKVKey(appID, key)
	metaKey := redisKVBytesMetaKey(appID)
	maxBytes := kvMaxBytesPerApp()

	nxFlag := 0
	if opts.Nx {
		nxFlag = 1
	}
	now := time.Now()
	nowStr := now.Format(time.RFC3339)

	runPut := func() (string, int64, error) {
		rawRes, err := luaKVPut.Run(ctx, rc, []string{fullKey, metaKey},
			string(val), nowStr, opts.TTLSeconds, nxFlag, opts.ExpectedVersion, maxBytes,
		).Slice()
		if err != nil {
			return "", 0, gerror.Wrap(err, "写入 Redis KV 失败")
		}
		return parseLuaStatusInt(rawRes)
	}

	status, num, err := runPut()
	if err != nil {
		return nil, err
	}
	// 若 O(1) 容量计数触顶，按 60s 冷却间隔执行一次精准校准回收 TTL 自然过期空间后再重试
	if status == "ERR_QUOTA" && r.tryReconcileAppBytes(ctx, rc, appID) {
		status, num, err = runPut()
		if err != nil {
			return nil, err
		}
	}

	switch status {
	case "OK":
		expStr := ""
		if opts.TTLSeconds > 0 {
			expStr = now.Add(time.Duration(opts.TTLSeconds) * time.Second).Format(time.RFC3339)
		}
		return &v1.KVItem{
			Key:       key,
			Value:     val,
			Version:   num,
			ExpiresAt: expStr,
			UpdatedAt: nowStr,
		}, nil
	case "ERR_NX":
		return nil, gerror.NewCodef(CodeKVConflict, "键 %q 已存在，NX 写入冲突", key)
	case "ERR_CAS":
		return nil, gerror.NewCodef(CodeKVConflict, "乐观锁版本冲突（期望 version=%d，当前 version=%d）", opts.ExpectedVersion, num)
	case "ERR_QUOTA":
		return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "应用 KV 总容量已达上限（最大 %s）", formatBytesHuman(maxBytes))
	default:
		return nil, gerror.Newf("写入 Redis KV 返回未知状态：%s", status)
	}
}

func (r *redisKVStore) Patch(ctx context.Context, appID int64, key string, opts KVPatchOptions) (*v1.KVItem, error) {
	if len(opts.Fields) == 0 && len(opts.RemoveFields) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "fields 与 remove_fields 不能同时为空")
	}
	fieldsJSON := ""
	if len(opts.Fields) > 0 {
		b, err := json.Marshal(opts.Fields)
		if err != nil {
			return nil, gerror.Wrap(err, "序列化 fields 失败")
		}
		fieldsJSON = string(b)
	}
	removeJSON := ""
	if len(opts.RemoveFields) > 0 {
		b, err := json.Marshal(opts.RemoveFields)
		if err != nil {
			return nil, gerror.Wrap(err, "序列化 remove_fields 失败")
		}
		removeJSON = string(b)
	}

	rc := r.clientFor(ctx, appID)
	fullKey := redisKVKey(appID, key)
	metaKey := redisKVBytesMetaKey(appID)
	maxValBytes := kvMaxValueBytes()
	maxBytes := kvMaxBytesPerApp()
	now := time.Now()
	nowStr := now.Format(time.RFC3339)

	runPatch := func() ([]any, error) {
		rawRes, err := luaKVPatch.Run(ctx, rc, []string{fullKey, metaKey},
			fieldsJSON, removeJSON, nowStr, opts.TTLSeconds, opts.ExpectedVersion, maxValBytes, maxBytes,
		).Slice()
		if err != nil {
			return nil, gerror.Wrap(err, "原子更新 Redis KV 字段失败")
		}
		return rawRes, nil
	}

	rawRes, err := runPatch()
	if err != nil {
		return nil, err
	}
	status, num, err := parseLuaStatusInt(rawRes)
	if err != nil {
		return nil, err
	}
	if status == "ERR_QUOTA" && r.tryReconcileAppBytes(ctx, rc, appID) {
		rawRes, err = runPatch()
		if err != nil {
			return nil, err
		}
		status, num, err = parseLuaStatusInt(rawRes)
		if err != nil {
			return nil, err
		}
	}

	switch status {
	case "OK":
		merged := ""
		if len(rawRes) > 2 {
			merged = fmt.Sprint(rawRes[2])
		}
		var pttlMs int64 = -1
		if len(rawRes) > 3 {
			pttlMs = toInt64Any(rawRes[3])
		}
		expStr := ""
		if pttlMs > 0 {
			expStr = now.Add(time.Duration(pttlMs) * time.Millisecond).Format(time.RFC3339)
		}
		return &v1.KVItem{
			Key:       key,
			Value:     json.RawMessage(merged),
			Version:   num,
			ExpiresAt: expStr,
			UpdatedAt: nowStr,
		}, nil
	case "ERR_NOT_OBJECT":
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前键值不是 JSON 对象，无法执行字段级合并")
	case "ERR_INVALID_FIELDS":
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "fields 必须是合法的 JSON 对象")
	case "ERR_VALUE_TOO_LARGE":
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "合并后单条 KV 值超过上限（最大 %d 字节）", maxValBytes)
	case "ERR_CAS":
		return nil, gerror.NewCodef(CodeKVConflict, "乐观锁版本冲突（期望 version=%d，当前 version=%d）", opts.ExpectedVersion, num)
	case "ERR_QUOTA":
		return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "应用 KV 总容量已达上限（最大 %s）", formatBytesHuman(maxBytes))
	default:
		return nil, gerror.Newf("原子更新 Redis KV 字段返回未知状态：%s", status)
	}
}

func (r *redisKVStore) Incr(ctx context.Context, appID int64, key string, opts KVIncrOptions) (*v1.KVItem, int64, error) {
	delta := opts.Delta
	if delta == 0 {
		delta = 1
	}
	rc := r.clientFor(ctx, appID)
	fullKey := redisKVKey(appID, key)
	metaKey := redisKVBytesMetaKey(appID)
	maxBytes := kvMaxBytesPerApp()
	now := time.Now()
	nowStr := now.Format(time.RFC3339)

	runIncr := func() ([]any, error) {
		rawRes, err := luaKVIncr.Run(ctx, rc, []string{fullKey, metaKey},
			delta, nowStr, opts.TTLSeconds, maxBytes,
		).Slice()
		if err != nil {
			return nil, gerror.Wrap(err, "原子增减 Redis KV 计数器失败")
		}
		return rawRes, nil
	}

	rawRes, err := runIncr()
	if err != nil {
		return nil, 0, err
	}
	status, num, err := parseLuaStatusInt(rawRes)
	if err != nil {
		return nil, 0, err
	}
	if status == "ERR_QUOTA" && r.tryReconcileAppBytes(ctx, rc, appID) {
		rawRes, err = runIncr()
		if err != nil {
			return nil, 0, err
		}
		status, num, err = parseLuaStatusInt(rawRes)
		if err != nil {
			return nil, 0, err
		}
	}

	switch status {
	case "OK":
		valStr := "0"
		if len(rawRes) > 2 {
			valStr = fmt.Sprint(rawRes[2])
		}
		nextVal, _ := strconv.ParseInt(valStr, 10, 64)
		var pttlMs int64 = -1
		if len(rawRes) > 3 {
			pttlMs = toInt64Any(rawRes[3])
		}
		expStr := ""
		if pttlMs > 0 {
			expStr = now.Add(time.Duration(pttlMs) * time.Millisecond).Format(time.RFC3339)
		}
		item := &v1.KVItem{
			Key:       key,
			Value:     json.RawMessage(valStr),
			Version:   num,
			ExpiresAt: expStr,
			UpdatedAt: nowStr,
		}
		return item, nextVal, nil
	case "ERR_NOT_NUMBER":
		return nil, 0, gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前键值不是数字类型，无法执行原子增减")
	case "ERR_QUOTA":
		return nil, 0, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "应用 KV 总容量已达上限（最大 %s）", formatBytesHuman(maxBytes))
	default:
		return nil, 0, gerror.Newf("原子增减 Redis KV 返回未知状态：%s", status)
	}
}

func (r *redisKVStore) Delete(ctx context.Context, appID int64, key string) error {
	_, err := r.DeleteWithOpts(ctx, appID, key, KVDeleteOptions{})
	return err
}

func (r *redisKVStore) DeleteWithOpts(ctx context.Context, appID int64, key string, opts KVDeleteOptions) (bool, error) {
	rc := r.clientFor(ctx, appID)
	rawRes, err := luaKVDelete.Run(ctx, rc, []string{redisKVKey(appID, key), redisKVBytesMetaKey(appID)}, opts.ExpectedVersion).Slice()
	if err != nil {
		return false, gerror.Wrap(err, "删除 Redis KV 失败")
	}
	status, num, err := parseLuaStatusInt(rawRes)
	if err != nil {
		return false, err
	}
	switch status {
	case "OK":
		return num > 0, nil
	case "ERR_CAS":
		return false, gerror.NewCodef(CodeKVConflict, "安全解锁版本冲突（期望 version=%d，当前 version=%d）", opts.ExpectedVersion, num)
	default:
		return false, gerror.Newf("删除 Redis KV 返回未知状态：%s", status)
	}
}

func (r *redisKVStore) List(ctx context.Context, appID int64, prefix string, limit int) ([]v1.KVItem, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rc := r.clientFor(ctx, appID)
	nsPrefix := redisKVPrefix(appID)
	pattern := nsPrefix + escapeRedisGlob(prefix) + "*"

	// 使用兼容 Cluster 全主分片的增量 SCAN，避免随机落点漏键并限制扫描上限防长尾阻塞
	maxScan := limit * 4
	if maxScan > 500 {
		maxScan = 500
	}
	matchedKeys, err := redisclient.ScanKeys(ctx, rc, pattern, maxScan, 200)
	if err != nil {
		return nil, gerror.Wrap(err, "扫描 Redis KV 失败")
	}
	if len(matchedKeys) == 0 {
		return []v1.KVItem{}, nil
	}

	sort.Strings(matchedKeys)
	if len(matchedKeys) > limit {
		matchedKeys = matchedKeys[:limit]
	}

	pipe := rc.Pipeline()
	getCmds := make([]*redis.StringCmd, len(matchedKeys))
	ttlCmds := make([]*redis.DurationCmd, len(matchedKeys))
	for i, k := range matchedKeys {
		getCmds[i] = pipe.Get(ctx, k)
		ttlCmds[i] = pipe.PTTL(ctx, k)
	}
	_, err = pipe.Exec(ctx)
	if err != nil && err != redis.Nil {
		return nil, gerror.Wrap(err, "批量读取 Redis KV 失败")
	}

	items := make([]v1.KVItem, 0, len(matchedKeys))
	for i, fullKey := range matchedKeys {
		raw, gErr := getCmds[i].Bytes()
		if gErr != nil {
			continue
		}
		logicalKey := strings.TrimPrefix(fullKey, nsPrefix)
		items = append(items, decodeRedisKVItem(logicalKey, raw, ttlCmds[i].Val()))
	}
	return items, nil
}

func (r *redisKVStore) PurgeApp(ctx context.Context, appID int64) error {
	rc := r.clientFor(ctx, appID)
	patterns := []string{
		redisKVPrefix(appID) + "*",
		fmt.Sprintf("fnd:r:{app:%d}:*", appID),
	}
	for _, pattern := range patterns {
		keys, err := redisclient.ScanAllKeys(ctx, rc, pattern)
		if err != nil {
			return gerror.Wrap(err, "清理应用 Redis 数据失败")
		}
		const batchSize = 200
		for i := 0; i < len(keys); i += batchSize {
			end := i + batchSize
			if end > len(keys) {
				end = len(keys)
			}
			if err = rc.Unlink(ctx, keys[i:end]...).Err(); err != nil {
				return gerror.Wrap(err, "批量移除应用 Redis 数据失败")
			}
		}
	}
	_ = rc.Del(ctx, redisKVBytesMetaKey(appID)).Err()
	return nil
}

// tryReconcileAppBytes 仅在 O(1) 容量计数触顶且距上次校准超过冷却期时，执行一次按需精准校准，
// 回收因 TTL 自动过期而未扣减的字节误差；返回 true 表示已完成校准可立即重试写入。
func (r *redisKVStore) tryReconcileAppBytes(ctx context.Context, rc redis.UniversalClient, appID int64) bool {
	now := time.Now()
	r.reconcileMu.Lock()
	if r.lastReconcileAt == nil {
		r.lastReconcileAt = make(map[int64]time.Time)
	}
	if last, ok := r.lastReconcileAt[appID]; ok && now.Sub(last) < kvReconcileCooldown {
		r.reconcileMu.Unlock()
		return false
	}
	r.lastReconcileAt[appID] = now
	r.reconcileMu.Unlock()

	keys, err := redisclient.ScanKeys(ctx, rc, redisKVPrefix(appID)+"*", 0, 500)
	if err != nil {
		return false
	}
	var totalBytes int64
	const batch = 200
	for i := 0; i < len(keys); i += batch {
		end := i + batch
		if end > len(keys) {
			end = len(keys)
		}
		pipe := rc.Pipeline()
		lenCmds := make([]*redis.IntCmd, end-i)
		for j, k := range keys[i:end] {
			lenCmds[j] = pipe.StrLen(ctx, k)
		}
		_, _ = pipe.Exec(ctx)
		for _, c := range lenCmds {
			if n := c.Val(); n > 0 {
				totalBytes += n
			}
		}
	}
	_ = rc.Set(ctx, redisKVBytesMetaKey(appID), strconv.FormatInt(totalBytes, 10), 0).Err()
	return true
}

func parseLuaStatusInt(res []any) (string, int64, error) {
	if len(res) < 1 {
		return "", 0, gerror.New("Redis Lua 脚本返回为空")
	}
	status := fmt.Sprint(res[0])
	var num int64
	if len(res) > 1 {
		num = toInt64Any(res[1])
	}
	return status, num, nil
}

func toInt64Any(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	default:
		n, _ := strconv.ParseInt(strings.TrimSpace(fmt.Sprint(v)), 10, 64)
		return n
	}
}

func decodeRedisKVItem(key string, raw []byte, pttl time.Duration) v1.KVItem {
	var env redisKVEnvelope
	val := json.RawMessage(raw)
	updatedAt := ""
	var ver int64 = 1
	if err := json.Unmarshal(raw, &env); err == nil && len(env.Value) > 0 && env.UpdatedAt != "" {
		val = env.Value
		updatedAt = env.UpdatedAt
		if env.Version > 0 {
			ver = env.Version
		}
	}
	expiresAt := ""
	if pttl > 0 {
		expiresAt = time.Now().Add(pttl).Format(time.RFC3339)
	}
	return v1.KVItem{
		Key:       key,
		Value:     val,
		Version:   ver,
		ExpiresAt: expiresAt,
		UpdatedAt: updatedAt,
	}
}

// escapeRedisGlob 转义前缀中的 Redis glob 通配符，防止用户输入 * ? [ ] 破坏前缀语义。
func escapeRedisGlob(prefix string) string {
	replacer := strings.NewReplacer(
		`\`, `\\`,
		`*`, `\*`,
		`?`, `\?`,
		`[`, `\[`,
		`]`, `\]`,
	)
	return replacer.Replace(prefix)
}
