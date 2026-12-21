package appdata

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/redis/go-redis/v9"

	v1 "github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/service/datapool"
)

// redisKVEnvelope 在 Redis 中存储原始 JSON 值与最近更新时间，TTL 由 Redis 原生维护。
type redisKVEnvelope struct {
	Value     json.RawMessage `json:"v"`
	UpdatedAt string          `json:"u"`
}

// redisKVStore 是基于 Redis / Valkey / Redis Cluster 的高速可扩容 KV 存储后端。
// 键名统一携带 Hash Tag `{app:<app_id>}`，保证同一应用的全部键落入相同 Cluster 槽位，
// 既可将不同应用水平打散到多节点，又能安全执行同应用 SCAN 与批量清理。
type redisKVStore struct {
	client redis.UniversalClient
}

func newRedisKVStore(client redis.UniversalClient) KVStore {
	return &redisKVStore{client: client}
}

// clientFor 优先路由至应用绑定的独立 Redis 数据节点（或平台默认 Redis 数据池），
// 实现用户 KV 与 Hub 系统 Redis 的彻底物理隔离；未配置数据池时兼容回落系统 Redis。
func (r *redisKVStore) clientFor(ctx context.Context, appID int64) redis.UniversalClient {
	if rc := datapool.ResolveRedisClientForApp(ctx, appID); rc != nil {
		return rc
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
	if err := validateKVPayload(val); err != nil {
		return nil, err
	}
	rc := r.clientFor(ctx, appID)
	fullKey := redisKVKey(appID, key)

	// 仅在写入新键时做应用级键数配额检查，覆盖已有键不额外增加数量
	exists, exErr := rc.Exists(ctx, fullKey).Result()
	if exErr != nil {
		return nil, gerror.Wrap(exErr, "校验 Redis KV 键存在性失败")
	}
	if exists == 0 {
		maxKeys := kvMaxKeysPerApp()
		if cnt, cntErr := r.countAppKeys(ctx, appID, maxKeys); cntErr == nil && cnt >= maxKeys {
			return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "应用 KV 键数已达上限（最大 %d 个）", maxKeys)
		}
	}

	now := time.Now()
	envBytes, err := json.Marshal(redisKVEnvelope{
		Value:     val,
		UpdatedAt: now.Format(time.RFC3339),
	})
	if err != nil {
		return nil, gerror.Wrap(err, "序列化 KV 记录失败")
	}

	var expiration time.Duration
	expStr := ""
	if ttlSec > 0 {
		expiration = time.Duration(ttlSec) * time.Second
		expStr = now.Add(expiration).Format(time.RFC3339)
	}
	if err = rc.Set(ctx, fullKey, envBytes, expiration).Err(); err != nil {
		return nil, gerror.Wrap(err, "写入 Redis KV 失败")
	}

	return &v1.KVItem{
		Key:       key,
		Value:     val,
		ExpiresAt: expStr,
		UpdatedAt: now.Format(time.RFC3339),
	}, nil
}

func (r *redisKVStore) Delete(ctx context.Context, appID int64, key string) error {
	if err := r.clientFor(ctx, appID).Del(ctx, redisKVKey(appID, key)).Err(); err != nil {
		return gerror.Wrap(err, "删除 Redis KV 失败")
	}
	return nil
}

func (r *redisKVStore) List(ctx context.Context, appID int64, prefix string, limit int) ([]v1.KVItem, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rc := r.clientFor(ctx, appID)
	nsPrefix := redisKVPrefix(appID)
	pattern := nsPrefix + escapeRedisGlob(prefix) + "*"

	// 使用增量 SCAN 避免阻塞 Redis 主线程，并限制最大扫描步数防长尾慢请求
	matchedKeys := make([]string, 0, limit)
	var cursor uint64
	const maxScanRounds = 200
	for round := 0; round < maxScanRounds; round++ {
		keys, nextCursor, err := rc.Scan(ctx, cursor, pattern, 100).Result()
		if err != nil {
			return nil, gerror.Wrap(err, "扫描 Redis KV 失败")
		}
		matchedKeys = append(matchedKeys, keys...)
		cursor = nextCursor
		if cursor == 0 || len(matchedKeys) >= limit*4 {
			break
		}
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
	_, err := pipe.Exec(ctx)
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
	pattern := redisKVPrefix(appID) + "*"
	var cursor uint64
	for {
		keys, nextCursor, err := rc.Scan(ctx, cursor, pattern, 200).Result()
		if err != nil {
			return gerror.Wrap(err, "清理应用 Redis KV 失败")
		}
		if len(keys) > 0 {
			if err = rc.Unlink(ctx, keys...).Err(); err != nil {
				return gerror.Wrap(err, "批量移除应用 Redis KV 失败")
			}
		}
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}
	return nil
}

func (r *redisKVStore) countAppKeys(ctx context.Context, appID int64, stopAt int) (int, error) {
	rc := r.clientFor(ctx, appID)
	pattern := redisKVPrefix(appID) + "*"
	var (
		cursor uint64
		total  int
	)
	for {
		keys, nextCursor, err := rc.Scan(ctx, cursor, pattern, 200).Result()
		if err != nil {
			return total, err
		}
		total += len(keys)
		if total >= stopAt || nextCursor == 0 {
			return total, nil
		}
		cursor = nextCursor
	}
}

func decodeRedisKVItem(key string, raw []byte, pttl time.Duration) v1.KVItem {
	var env redisKVEnvelope
	val := json.RawMessage(raw)
	updatedAt := ""
	if err := json.Unmarshal(raw, &env); err == nil && len(env.Value) > 0 && env.UpdatedAt != "" {
		val = env.Value
		updatedAt = env.UpdatedAt
	}
	expiresAt := ""
	if pttl > 0 {
		expiresAt = time.Now().Add(pttl).Format(time.RFC3339)
	}
	return v1.KVItem{
		Key:       key,
		Value:     val,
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
