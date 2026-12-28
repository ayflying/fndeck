package consts

import "strings"

// Version 为服务语义化版本号，与仓库根目录 VERSION 文件保持一致；
// 生产构建时可通过 -ldflags "-X github.com/ayflying/fndeck/server/internal/consts.Version=x.y.z" 覆盖。
var Version = "0.5.1"

// BuildCommit 为构建时的 Git Commit 短哈希（7 位十六进制）；
// 生产构建时通过 -ldflags "-X github.com/ayflying/fndeck/server/internal/consts.BuildCommit=<sha>" 注入，
// 供 Hub 精确识别同一语义版本号下不同镜像提交的更新状态。
var BuildCommit = ""

// CurrentVersion 返回去空白后的规范版本号，供 /health 与 OpenAPI 等处统一复用。
func CurrentVersion() string {
	v := strings.TrimSpace(Version)
	v = strings.TrimPrefix(v, "v")
	if v == "" {
		return "dev"
	}
	return v
}

// CurrentBuildCommit 返回规范化后的构建短 Commit（最多 12 位小写字符，未注入时返回空字符串）。
func CurrentBuildCommit() string {
	c := strings.ToLower(strings.TrimSpace(BuildCommit))
	if len(c) > 12 {
		c = c[:12]
	}
	return c
}
