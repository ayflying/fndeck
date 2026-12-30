// Package main 提供 fndeck PostgreSQL 主数据库版本化迁移命令。
// 支持 up（升级到最新或指定步数）、down（回滚）、version（查看当前版本）和 force（修复脏版本）。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/joho/godotenv"

	"github.com/ayflying/fndeck/server/internal/service/hubjoin"
)

func main() {
	var (
		action        string
		steps         int
		forceVersion  int
		migrationsDir string
		dsn           string
		envFile       string
	)

	flag.StringVar(&action, "action", "up", "迁移操作：up / down / version / force")
	flag.IntVar(&steps, "steps", 0, "up 或 down 时可选的步数（0 表示执行全部）")
	flag.IntVar(&forceVersion, "version", -1, "force 操作指定的目标版本号")
	flag.StringVar(&migrationsDir, "dir", "manifest/migrations", "迁移 SQL 目录路径")
	flag.StringVar(&dsn, "dsn", "", "PostgreSQL 连接串（优先读取参数，否则读取环境变量 FNDECK_DB_DSN）")
	flag.StringVar(&envFile, "env", ".env", "可选的 .env 环境变量文件路径")
	flag.Parse()

	// 自动加载本地 .env（文件不存在时不报错，允许直接通过系统环境变量注入）
	if envFile != "" {
		_ = godotenv.Load(envFile)
	}
	// 新 Hub 副本采用一次性加入令牌模式时，在迁移阶段自动拉取并落盘集群连接配置
	if err := hubjoin.EnsureBootstrappedFromEnv(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "错误：Hub 集群自动引导失败：%v\n", err)
		os.Exit(1)
	}

	if dsn == "" {
		dsn = os.Getenv("FNDECK_DB_DSN")
	}
	if dsn == "" {
		fmt.Fprintln(os.Stderr, "错误：未提供 PostgreSQL 连接串，请通过 -dsn 参数或环境变量 FNDECK_DB_DSN 配置")
		os.Exit(1)
	}

	absDir, err := filepath.Abs(migrationsDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误：解析迁移目录失败：%v\n", err)
		os.Exit(1)
	}
	sourceURL := "file://" + filepath.ToSlash(absDir)

	m, err := migrate.New(sourceURL, dsn)
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误：初始化迁移实例失败：%v\n", err)
		os.Exit(1)
	}
	defer func() {
		_, _ = m.Close()
	}()

	switch action {
	case "up":
		if steps > 0 {
			err = m.Steps(steps)
		} else {
			err = m.Up()
		}
		if errors.Is(err, migrate.ErrNoChange) {
			fmt.Println("数据库已是最新版本，无需执行迁移")
			return
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "错误：执行向上迁移失败：%v\n", err)
			os.Exit(1)
		}
		printVersion(m, "向上迁移完成")

	case "down":
		if steps > 0 {
			err = m.Steps(-steps)
		} else {
			err = m.Down()
		}
		if errors.Is(err, migrate.ErrNoChange) {
			fmt.Println("当前没有可回滚的迁移版本")
			return
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "错误：执行回滚失败：%v\n", err)
			os.Exit(1)
		}
		printVersion(m, "回滚完成")

	case "version":
		printVersion(m, "当前数据库版本")

	case "force":
		if forceVersion < 0 {
			fmt.Fprintln(os.Stderr, "错误：force 操作必须通过 -version 指定非负版本号")
			os.Exit(1)
		}
		if err = m.Force(forceVersion); err != nil {
			fmt.Fprintf(os.Stderr, "错误：强制设置版本失败：%v\n", err)
			os.Exit(1)
		}
		printVersion(m, "已强制更新版本标记")

	default:
		fmt.Fprintf(os.Stderr, "错误：不支持的迁移操作 %q，仅支持 up / down / version / force\n", action)
		os.Exit(1)
	}
}

func printVersion(m *migrate.Migrate, prefix string) {
	v, dirty, err := m.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		fmt.Printf("%s：无迁移记录（version=nil）\n", prefix)
		return
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "警告：读取迁移版本失败：%v\n", err)
		return
	}
	fmt.Printf("%s：version=%d, dirty=%v\n", prefix, v, dirty)
}
