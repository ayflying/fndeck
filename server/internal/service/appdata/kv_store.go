package appdata

import (
	"context"
	"encoding/json"
	"net/http"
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

	defaultKVMaxValueBytes = 256 * 1024       // 单条 KV 值默认上限 256KB
	defaultKVMaxBytesPerApp = 64 * 1024 * 1024 // 单个应用默认 KV 总容量上限 64MB（设为 0 表示不限制，不再限制键数量）
)

// CodeKVConflict 表示 KV 分布式锁冲突（NX 键已存在）或乐观锁 CAS 版本不匹配（映射 HTTP 409）。
var CodeKVConflict = gcode.New(http.StatusConflict, "kv conflict", nil)

// KVPutOptions 定义 KV 写入的可选原子并发控制参数。
type KVPutOptions struct {
	TTLSeconds      int   // 可选过期秒数（0 表示永不过期）
	Nx              bool  // 为 true 时仅在键不存在或已过期时写入（分布式租约锁/防重）
	ExpectedVersion int64 // >0 时启用乐观锁 CAS，仅当前版本匹配时允许写入
}

// KVPatchOptions 定义 JSON 对象顶层字段级原子合并/删除参数。
type KVPatchOptions struct {
	Fields          map[string]any // 待合并写入的顶层字段
	RemoveFields    []string       // 待移除的顶层字段名
	TTLSeconds      int            // >0 时覆盖 TTL；0 表示保留原有 TTL
	ExpectedVersion int64          // >0 时启用乐观锁 CAS
}

// KVIncrOptions 定义原子整数计数器增减参数。
type KVIncrOptions struct {
	Delta      int64 // 增量（可正可负，0 时默认按 +1 处理）
	TTLSeconds int   // >0 时覆盖 TTL；0 表示保留原有 TTL
}

// KVDeleteOptions 定义 KV 删除的可选安全解锁参数。
type KVDeleteOptions struct {
	ExpectedVersion int64 // >0 时仅当前版本匹配时才删除，避免锁过期后误删其他实例持有的锁
}

// KVStore 抽象应用内置 KV 存储后端，支持 Redis（单机/哨兵/Cluster）与 PostgreSQL 平滑切换。
// 所有写入均按总容量（字节）与调用次数（RU/WU）限额，彻底取消键数量硬上限与新建键 SCAN。
type KVStore interface {
	Backend() string
	Get(ctx context.Context, appID int64, key string) (*v1.KVItem, error)
	Put(ctx context.Context, appID int64, key string, val json.RawMessage, ttlSec int) (*v1.KVItem, error)
	PutWithOpts(ctx context.Context, appID int64, key string, val json.RawMessage, opts KVPutOptions) (*v1.KVItem, error)
	Patch(ctx context.Context, appID int64, key string, opts KVPatchOptions) (*v1.KVItem, error)
	Incr(ctx context.Context, appID int64, key string, opts KVIncrOptions) (*v1.KVItem, int64, error)
	Delete(ctx context.Context, appID int64, key string) error
	DeleteWithOpts(ctx context.Context, appID int64, key string, opts KVDeleteOptions) (bool, error)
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

// kvMaxBytesPerApp 返回单个应用允许占用的 KV 总字节上限（0 表示不限制，彻底替代旧版键数硬上限）。
func kvMaxBytesPerApp() int64 {
	if raw := strings.TrimSpace(os.Getenv("FNDECK_KV_MAX_BYTES_PER_APP")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n >= 0 {
			return n
		}
	}
	return defaultKVMaxBytesPerApp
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

// formatBytesHuman 将字节数格式化为易读容量文案（如 64 MB / 512 KB）。
func formatBytesHuman(b int64) string {
	switch {
	case b >= 1024*1024:
		return strconv.FormatInt(b/(1024*1024), 10) + " MB"
	case b >= 1024:
		return strconv.FormatInt(b/1024, 10) + " KB"
	default:
		return strconv.FormatInt(b, 10) + " B"
	}
}
