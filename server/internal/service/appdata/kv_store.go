package appdata

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/redis/go-redis/v9"

	v1 "github.com/ayflying/fndeck/server/api/data/v1"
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

// DefaultKVStore 按环境变量懒加载全局 KV 后端：
// 配置了 FNDECK_REDIS_URL 或 FNDECK_REDIS_ADDRS 时连接 Redis；否则透明降级为 PostgreSQL app_kv。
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

	opts, enabled, err := buildRedisUniversalOptionsFromEnv()
	if err != nil {
		g.Log().Warningf(context.Background(), "解析 Redis 配置失败，KV 已降级为 PostgreSQL: %v", err)
		defaultKVStore = newPGKVStore()
		return defaultKVStore
	}
	if !enabled {
		defaultKVStore = newPGKVStore()
		return defaultKVStore
	}

	client := redis.NewUniversalClient(opts)
	pingCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if pingErr := client.Ping(pingCtx).Err(); pingErr != nil {
		_ = client.Close()
		g.Log().Warningf(context.Background(), "连接 Redis 失败（%v），KV 已自动降级为 PostgreSQL", pingErr)
		defaultKVStore = newPGKVStore()
		return defaultKVStore
	}

	g.Log().Infof(context.Background(), "fndeck KV 存储已启用 Redis 后端（节点数: %d）", len(opts.Addrs))
	defaultKVStore = newRedisKVStore(client)
	return defaultKVStore
}

// ResetDefaultKVStore 重置全局 KVStore 缓存（仅用于单元测试或配置刷新）。
func ResetDefaultKVStore() {
	defaultKVStoreMu.Lock()
	defer defaultKVStoreMu.Unlock()
	if r, ok := defaultKVStore.(*redisKVStore); ok && r != nil && r.client != nil {
		_ = r.client.Close()
	}
	defaultKVStore = nil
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

// buildRedisUniversalOptionsFromEnv 解析单机、哨兵与 Cluster 多种环境变量形态：
// 1. FNDECK_REDIS_URL：支持 redis://[:pass@]host:6379/0、rediss://... 或逗号分隔多节点 Cluster
// 2. FNDECK_REDIS_ADDRS：逗号分隔节点地址（搭配 FNDECK_REDIS_PASSWORD / FNDECK_REDIS_DB / FNDECK_REDIS_MASTER_NAME）
func buildRedisUniversalOptionsFromEnv() (*redis.UniversalOptions, bool, error) {
	rawURL := strings.TrimSpace(os.Getenv("FNDECK_REDIS_URL"))
	rawAddrs := strings.TrimSpace(os.Getenv("FNDECK_REDIS_ADDRS"))
	if rawURL == "" && rawAddrs == "" {
		return nil, false, nil
	}

	opts := &redis.UniversalOptions{
		Password:   os.Getenv("FNDECK_REDIS_PASSWORD"),
		MasterName: strings.TrimSpace(os.Getenv("FNDECK_REDIS_MASTER_NAME")),
		PoolSize:   32,
	}
	if dbRaw := strings.TrimSpace(os.Getenv("FNDECK_REDIS_DB")); dbRaw != "" {
		if dbNum, err := strconv.Atoi(dbRaw); err == nil && dbNum >= 0 {
			opts.DB = dbNum
		}
	}

	if rawURL != "" {
		// 支持逗号分隔多个 URL 或主 URL + 多主机（用于 Redis Cluster）
		parts := splitNonEmpty(rawURL, ",")
		addrs := make([]string, 0, len(parts))
		for i, part := range parts {
			if strings.Contains(part, "://") {
				u, err := url.Parse(part)
				if err != nil {
					return nil, false, gerror.Wrapf(err, "解析 FNDECK_REDIS_URL 第 %d 项失败", i+1)
				}
				host := u.Host
				if host == "" {
					return nil, false, gerror.New("FNDECK_REDIS_URL 缺少主机地址")
				}
				if !strings.Contains(host, ":") {
					host += ":6379"
				}
				addrs = append(addrs, host)
				if i == 0 {
					if u.User != nil {
						if user := u.User.Username(); user != "" {
							opts.Username = user
						}
						if pwd, ok := u.User.Password(); ok {
							opts.Password = pwd
						}
					}
					if p := strings.Trim(u.Path, "/"); p != "" {
						if dbNum, err := strconv.Atoi(p); err == nil && dbNum >= 0 {
							opts.DB = dbNum
						}
					}
					if strings.EqualFold(u.Scheme, "rediss") {
						opts.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
					}
				}
			} else {
				addr := part
				if !strings.Contains(addr, ":") {
					addr += ":6379"
				}
				addrs = append(addrs, addr)
			}
		}
		opts.Addrs = addrs
	} else {
		opts.Addrs = splitNonEmpty(rawAddrs, ",")
	}

	if len(opts.Addrs) == 0 {
		return nil, false, gerror.New("Redis 节点地址不能为空")
	}
	// Redis Cluster 模式不支持自定义 DB 编号，自动归零避免初始化报错
	if len(opts.Addrs) > 1 && opts.MasterName == "" {
		opts.DB = 0
	}
	return opts, true, nil
}

func splitNonEmpty(raw, sep string) []string {
	parts := strings.Split(raw, sep)
	res := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			res = append(res, t)
		}
	}
	return res
}
