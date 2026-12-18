package main

import (
	_ "github.com/gogf/gf/contrib/drivers/pgsql/v2"

	_ "github.com/ayflying/fndeck/server/internal/packed"

	"github.com/gogf/gf/v2/os/gctx"
	"github.com/joho/godotenv"

	"github.com/ayflying/fndeck/server/internal/cmd"
	"github.com/ayflying/fndeck/server/internal/service/bootstrap"
)

func main() {
	// 优先加载同目录 .env 文件（不存在时忽略，支持通过系统环境变量注入敏感配置）
	_ = godotenv.Load(".env")
	bootstrap.InitDatabaseFromEnv()
	cmd.Main.Run(gctx.GetInitCtx())
}
