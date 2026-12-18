package consts

import "strings"

// Version 为服务语义化版本号，与仓库根目录 VERSION 文件保持一致；
// 生产构建时可通过 -ldflags "-X github.com/ayflying/fndeck/server/internal/consts.Version=x.y.z" 覆盖。
var Version = "0.3.0"

// CurrentVersion 返回去空白后的规范版本号，供 /health 与 OpenAPI 等处统一复用。
func CurrentVersion() string {
	v := strings.TrimSpace(Version)
	v = strings.TrimPrefix(v, "v")
	if v == "" {
		return "dev"
	}
	return v
}
