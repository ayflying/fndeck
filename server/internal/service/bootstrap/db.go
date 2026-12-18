// Package bootstrap 提供主程序与集成测试共用的基础设施初始化逻辑。
package bootstrap

import (
	"os"
	"strings"

	"github.com/gogf/gf/v2/database/gdb"
)

// InitDatabaseFromEnv 根据环境变量 GF_DATABASE_DEFAULT_LINK 初始化默认 PostgreSQL 连接组。
// 之所以显式设置，是因为 manifest/config/config.yaml 仅保存非敏感占位配置，
// 真实数据库连接串统一由 .env 或容器环境变量注入，主程序与测试共用同一逻辑。
func InitDatabaseFromEnv() {
	link := strings.TrimSpace(os.Getenv("GF_DATABASE_DEFAULT_LINK"))
	if link == "" {
		return
	}
	gdb.SetConfigGroup(gdb.DefaultGroupName, gdb.ConfigGroup{
		gdb.ConfigNode{
			Type:                 "pgsql",
			Link:                 link,
			CreatedAt:            "created_at",
			UpdatedAt:            "updated_at",
			DeletedAt:            "deleted_at",
			TimeMaintainDisabled: false,
		},
	})
}
