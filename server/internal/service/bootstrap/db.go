// Package bootstrap 提供主程序与集成测试共用的基础设施初始化逻辑。
package bootstrap

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/database/gdb"
)

const (
	// 默认主库连接池上限：远低于 PostgreSQL 默认 max_connections=100，
	// 防止磁盘 fsync 抖动或慢查询瞬间撑爆全库连接数（含 superuser 预留连接）。
	defaultDBMaxOpen     = 25
	defaultDBMaxIdle     = 10
	defaultDBMaxLifeTime = 5 * time.Minute
	defaultDBMaxIdleTime = 2 * time.Minute
)

// BuildConfigNodeFromEnv 根据环境变量构建默认 PostgreSQL 连接节点配置。
// 除必填连接串 GF_DATABASE_DEFAULT_LINK 外，支持通过以下可选变量覆盖连接池上限：
// - GF_DATABASE_DEFAULT_MAX_OPEN（默认 25）
// - GF_DATABASE_DEFAULT_MAX_IDLE（默认 10，且不超过 maxOpen）
// - GF_DATABASE_DEFAULT_MAX_LIFETIME（默认 5m，支持 Go 时长格式或纯秒数）
// - GF_DATABASE_DEFAULT_MAX_IDLE_TIME（默认 2m，支持 Go 时长格式或纯秒数）
func BuildConfigNodeFromEnv() (gdb.ConfigNode, bool) {
	link := strings.TrimSpace(os.Getenv("GF_DATABASE_DEFAULT_LINK"))
	if link == "" {
		return gdb.ConfigNode{}, false
	}
	var (
		maxOpen     = parsePositiveIntEnv("GF_DATABASE_DEFAULT_MAX_OPEN", defaultDBMaxOpen)
		maxIdle     = parsePositiveIntEnv("GF_DATABASE_DEFAULT_MAX_IDLE", defaultDBMaxIdle)
		maxLifeTime = parsePositiveDurationEnv("GF_DATABASE_DEFAULT_MAX_LIFETIME", defaultDBMaxLifeTime)
		maxIdleTime = parsePositiveDurationEnv("GF_DATABASE_DEFAULT_MAX_IDLE_TIME", defaultDBMaxIdleTime)
	)
	if maxIdle > maxOpen {
		maxIdle = maxOpen
	}
	return gdb.ConfigNode{
		Type:                 "pgsql",
		Link:                 link,
		MaxIdleConnCount:     maxIdle,
		MaxOpenConnCount:     maxOpen,
		MaxConnLifeTime:      maxLifeTime,
		MaxIdleConnTime:      maxIdleTime,
		CreatedAt:            "created_at",
		UpdatedAt:            "updated_at",
		DeletedAt:            "deleted_at",
		TimeMaintainDisabled: false,
	}, true
}

// InitDatabaseFromEnv 根据环境变量 GF_DATABASE_DEFAULT_LINK 初始化默认 PostgreSQL 连接组。
// 之所以显式设置，是因为 manifest/config/config.yaml 仅保存非敏感占位配置，
// 真实数据库连接串统一由 .env 或容器环境变量注入，主程序与测试共用同一逻辑。
func InitDatabaseFromEnv() {
	node, ok := BuildConfigNodeFromEnv()
	if !ok {
		return
	}
	gdb.SetConfigGroup(gdb.DefaultGroupName, gdb.ConfigGroup{node})
}

func parsePositiveIntEnv(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}

func parsePositiveDurationEnv(key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		return d
	}
	if sec, err := strconv.Atoi(raw); err == nil && sec > 0 {
		return time.Duration(sec) * time.Second
	}
	return fallback
}
