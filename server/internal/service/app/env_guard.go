package app

import (
	"regexp"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
)

var validEnvKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

var reservedRuntimeEnvKeys = map[string]struct{}{
	"PORT":                {},
	"DATABASE_URL":        {},
	"REDIS_URL":           {},
	"PATH":                {},
	"HOME":            {},
	"NODE_OPTIONS":    {},
	"NODE_PATH":       {},
	"PYTHONPATH":      {},
	"PYTHONSTARTUP":   {},
	"PYTHONHOME":      {},
	"LD_PRELOAD":      {},
	"LD_LIBRARY_PATH": {},
	"LD_AUDIT":        {},
	"BUN_CONFIG_REGISTRY": {},
}

// IsReservedRuntimeEnvKey 判断环境变量键名是否属于平台保留或运行时劫持敏感键。
func IsReservedRuntimeEnvKey(key string) bool {
	upper := strings.ToUpper(strings.TrimSpace(key))
	if upper == "" {
		return true
	}
	if strings.HasPrefix(upper, "FNDECK_") || strings.HasPrefix(upper, "LD_") {
		return true
	}
	_, reserved := reservedRuntimeEnvKeys[upper]
	return reserved
}

// ValidateUserEnvKey 校验用户提交的环境变量键名格式，拒绝非法字符、系统保留前缀与运行时劫持变量。
func ValidateUserEnvKey(key string) error {
	k := strings.TrimSpace(key)
	if k == "" {
		return gerror.NewCode(gcode.CodeValidationFailed, "环境变量键名不能为空")
	}
	if !validEnvKeyRe.MatchString(k) {
		return gerror.NewCode(gcode.CodeValidationFailed, "环境变量键名格式不合法（仅允许字母、数字和下划线，且不能以数字开头）："+k)
	}
	if IsReservedRuntimeEnvKey(k) {
		return gerror.NewCode(gcode.CodeValidationFailed, "禁止修改系统保留或运行时敏感环境变量："+k)
	}
	return nil
}
