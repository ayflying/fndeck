package main

import (
	"context"
	"fmt"
	"os"

	_ "github.com/gogf/gf/contrib/drivers/pgsql/v2"

	_ "github.com/ayflying/fndeck/server/internal/packed"

	"github.com/gogf/gf/v2/os/gctx"
	"github.com/joho/godotenv"

	"github.com/ayflying/fndeck/server/internal/cmd"
	"github.com/ayflying/fndeck/server/internal/service/bootstrap"
	"github.com/ayflying/fndeck/server/internal/service/hubjoin"
)

func main() {
	// 优先加载同目录 .env 文件（不存在时忽略，支持通过系统环境变量注入敏感配置）
	_ = godotenv.Load(".env")
	// 若配置了 FNDECK_BOOTSTRAP_HUB + FNDECK_HUB_JOIN_TOKEN 或存在本地持久化引导文件，自动完成集群引导
	if err := hubjoin.EnsureBootstrappedFromEnv(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "错误：Hub 集群自动引导失败：%v\n", err)
		os.Exit(1)
	}
	bootstrap.InitDatabaseFromEnv()
	cmd.Main.Run(gctx.GetInitCtx())
}
