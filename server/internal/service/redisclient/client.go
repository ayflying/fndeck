// Package redisclient 提供全局复用的 Redis / Valkey / Redis Cluster 连接池。
// 统一服务于 KV 存储、多副本 Hub 隧道归属路由与网关分布式 QPS 限流，避免各模块重复建池。
package redisclient

import (
	"context"
	"crypto/tls"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/redis/go-redis/v9"
)

var (
	mu          sync.RWMutex
	initialized bool
	cached      redis.UniversalClient
)

// Default 懒加载并返回全局 Redis 客户端；未配置环境变量或连接失败时返回 nil（由调用方降级为单机模式）。
func Default() redis.UniversalClient {
	mu.RLock()
	if initialized {
		c := cached
		mu.RUnlock()
		return c
	}
	mu.RUnlock()

	mu.Lock()
	defer mu.Unlock()
	if initialized {
		return cached
	}
	initialized = true

	opts, enabled, err := BuildUniversalOptionsFromEnv()
	if err != nil {
		g.Log().Warningf(context.Background(), "解析 Redis 配置失败，已降级为单机模式: %v", err)
		return nil
	}
	if !enabled {
		return nil
	}

	client := redis.NewUniversalClient(opts)
	pingCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if pingErr := client.Ping(pingCtx).Err(); pingErr != nil {
		_ = client.Close()
		g.Log().Warningf(context.Background(), "连接 Redis 失败（%v），已自动降级为单机模式", pingErr)
		return nil
	}

	g.Log().Infof(context.Background(), "fndeck 已连接共享 Redis 协调后端（节点数: %d）", len(opts.Addrs))
	cached = client
	return cached
}

// Enabled 判断当前进程是否已成功启用共享 Redis 后端。
func Enabled() bool {
	return Default() != nil
}

// Reset 重置全局 Redis 单例连接（供单元测试或动态重载使用）。
func Reset() {
	mu.Lock()
	defer mu.Unlock()
	if cached != nil {
		_ = cached.Close()
	}
	cached = nil
	initialized = false
}

// ParseUniversalOptions 将单机、哨兵（传 masterName）或逗号分隔的 Redis Cluster 连接串解析为 UniversalOptions。
func ParseUniversalOptions(rawURL, masterName string) (*redis.UniversalOptions, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, gerror.New("Redis 连接串不能为空")
	}
	opts := &redis.UniversalOptions{
		MasterName: strings.TrimSpace(masterName),
		PoolSize:   48,
	}
	parts := splitNonEmpty(rawURL, ",")
	addrs := make([]string, 0, len(parts))
	for i, part := range parts {
		if strings.Contains(part, "://") {
			u, err := url.Parse(part)
			if err != nil {
				return nil, gerror.Wrapf(err, "解析 Redis 连接串第 %d 项失败", i+1)
			}
			host := u.Host
			if host == "" {
				return nil, gerror.New("Redis 连接串缺少主机地址")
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
	if len(addrs) == 0 {
		return nil, gerror.New("Redis 节点地址不能为空")
	}
	opts.Addrs = addrs
	// Redis Cluster 模式不支持自定义 DB 编号，自动归零避免初始化报错
	if len(opts.Addrs) > 1 && opts.MasterName == "" {
		opts.DB = 0
	}
	return opts, nil
}

// BuildUniversalOptionsFromEnv 解析单机、哨兵与 Cluster 多种环境变量形态：
// 1. FNDECK_REDIS_URL：支持 redis://[:pass@]host:6379/0、rediss://... 或逗号分隔多节点 Cluster
// 2. FNDECK_REDIS_ADDRS：逗号分隔节点地址（搭配 FNDECK_REDIS_PASSWORD / FNDECK_REDIS_DB / FNDECK_REDIS_MASTER_NAME）
func BuildUniversalOptionsFromEnv() (*redis.UniversalOptions, bool, error) {
	rawURL := strings.TrimSpace(os.Getenv("FNDECK_REDIS_URL"))
	rawAddrs := strings.TrimSpace(os.Getenv("FNDECK_REDIS_ADDRS"))
	if rawURL == "" && rawAddrs == "" {
		return nil, false, nil
	}

	masterName := strings.TrimSpace(os.Getenv("FNDECK_REDIS_MASTER_NAME"))
	var opts *redis.UniversalOptions
	if rawURL != "" {
		parsed, err := ParseUniversalOptions(rawURL, masterName)
		if err != nil {
			return nil, false, err
		}
		opts = parsed
		if opts.Password == "" {
			opts.Password = os.Getenv("FNDECK_REDIS_PASSWORD")
		}
	} else {
		opts = &redis.UniversalOptions{
			Addrs:      splitNonEmpty(rawAddrs, ","),
			Password:   os.Getenv("FNDECK_REDIS_PASSWORD"),
			MasterName: masterName,
			PoolSize:   48,
		}
	}
	if dbRaw := strings.TrimSpace(os.Getenv("FNDECK_REDIS_DB")); dbRaw != "" && opts.DB == 0 {
		if dbNum, err := strconv.Atoi(dbRaw); err == nil && dbNum >= 0 {
			opts.DB = dbNum
		}
	}
	if len(opts.Addrs) == 0 {
		return nil, false, gerror.New("Redis 节点地址不能为空")
	}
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
