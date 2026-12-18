package appdata

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/data/v1"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

const (
	// KVBackendPostgres 表示未配置 Redis 时的 PostgreSQL app_kv 降级后端。
	KVBackendPostgres = "postgres"
	// KVBackendRedis 表示启用 Redis / Valkey / Redis Cluster 的高速 KV 后端。
	KVBackendRedis = "redis"

	defaultKVMaxValueBytes = 256 * 1024 // 单条 KV 值默认上限 256KB
	defaultKVMaxKeysPerApp = 10000      // 单个应用默认键数上限
)

// KVStore 抽象应用内置 KV 存储后端，支持 Redis（单机/哨兵/Cluster）与 PostgreSQL 平滑切换。
type KVStore interface {
	Backend() string
	Get(ctx context.Context, appID int64, key string) (*v1.KVItem, error)
	Put(ctx context.Context, appID int64, key string, val json.RawMessage, ttlSec int) (*v1.KVItem, error)
	Delete(ctx context.Context, appID int64, key string) error
	List(ctx context.Context, appID int64, prefix string, limit int) ([]v1.KVItem, error)
	PurgeApp(ctx context.Context, appID int64) error
}

var (
	defaultKVStoreMu sync.RWMutex
	defaultKVStore   KVStore
)

// DefaultKVStore 按全局共享 Redis 客户端懒加载 KV 后端；未启用 Redis 时透明降级回 PG app_kv。
func DefaultKVStore() KVStore {
	defaultKVStoreMu.RLock()
	if defaultKVStore != nil {
		st := defaultKVStore
		defaultKVStoreMu.RUnlock()
		return st
	}
	defaultKVStoreMu.RUnlock()

	defaultKVStoreMu.Lock()
	defer defaultKVStoreMu.Unlock()
	if defaultKVStore != nil {
		return defaultKVStore
	}
	if client := redisclient.Default(); client != nil {
		defaultKVStore = newRedisKVStore(client)
		return defaultKVStore
	}
	defaultKVStore = newPGKVStore()
	return defaultKVStore
}

// ResetDefaultKVStore 重置全局 KVStore 缓存与共享 Redis 单例（供单元测试使用）。
func ResetDefaultKVStore() {
	defaultKVStoreMu.Lock()
	defaultKVStore = nil
	defaultKVStoreMu.Unlock()
	redisclient.Reset()
}

// kvMaxValueBytes 返回单条 KV Value 允许的最大字节数。
func kvMaxValueBytes() int {
	if raw := strings.TrimSpace(os.Getenv("FNDECK_KV_MAX_VALUE_BYTES")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1024 {
			return n
		}
	}
	return defaultKVMaxValueBytes
}

// kvMaxKeysPerApp 返回单个应用允许保存的最大 KV 键数量。
func kvMaxKeysPerApp() int {
	if raw := strings.TrimSpace(os.Getenv("FNDECK_KV_MAX_KEYS_PER_APP")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 10 {
			return n
		}
	}
	return defaultKVMaxKeysPerApp
}

// validateKVPayload 统一校验 JSON 合法性与单值体积上限。
func validateKVPayload(val json.RawMessage) error {
	if !json.Valid(val) {
		return gerror.NewCode(gcode.CodeValidationFailed, "value 必须是合法的 JSON 内容")
	}
	if maxBytes := kvMaxValueBytes(); len(val) > maxBytes {
		return gerror.NewCodef(gcode.CodeValidationFailed, "单条 KV 值超过上限（最大 %d 字节）", maxBytes)
	}
	return nil
}
