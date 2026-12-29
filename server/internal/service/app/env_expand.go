package app

import (
	"regexp"
	"strings"
)

var envPlaceholderRe = regexp.MustCompile(`\$\$|\$\{([A-Za-z_][A-Za-z0-9_]{0,127})\}`)

const maxEnvExpandDepth = 5

// expandUserEnvTemplates 对用户自定义环境变量中的 ${VAR} 占位符执行受控模板展开：
//   - 允许引用全部平台自动注入的系统变量（如 ${FNDECK_PG_HOST}、${FNDECK_PG_PASS}、${DATABASE_URL}、${REDIS_URL} 等）
//     以及其他用户自定义环境变量，便于给第三方镜像设置别名或按需拼接自定义连接串格式；
//   - 支持 $$ 转义为字面量 $；
//   - 未定义变量原样保留，避免误伤业务字符串中的 ${...} 表达式；
//   - 内置环检测与最大展开深度限制（5 层），杜绝自引用死循环；
//   - 系统变量始终占据最高优先级，绝不被用户变量覆盖。
func expandUserEnvTemplates(systemVars, userVars map[string]string) map[string]string {
	merged := make(map[string]string, len(systemVars)+len(userVars))
	resolvedUser := make(map[string]string, len(userVars))
	visiting := make(map[string]bool)

	var resolve func(key string, depth int) (string, bool)
	resolve = func(key string, depth int) (string, bool) {
		if sysVal, ok := systemVars[key]; ok {
			return sysVal, true
		}
		if doneVal, ok := resolvedUser[key]; ok {
			return doneVal, true
		}
		rawVal, ok := userVars[key]
		if !ok {
			return "", false
		}
		if depth >= maxEnvExpandDepth || visiting[key] {
			return rawVal, true
		}
		visiting[key] = true
		expanded := expandString(rawVal, depth+1, resolve)
		delete(visiting, key)
		resolvedUser[key] = expanded
		return expanded, true
	}

	for k := range userVars {
		if _, isSys := systemVars[k]; isSys {
			continue
		}
		val, _ := resolve(k, 0)
		merged[k] = val
	}
	for k, v := range systemVars {
		merged[k] = v
	}
	return merged
}

func expandString(raw string, depth int, lookup func(key string, depth int) (string, bool)) string {
	if !strings.Contains(raw, "$") {
		return raw
	}
	return envPlaceholderRe.ReplaceAllStringFunc(raw, func(match string) string {
		if match == "$$" {
			return "$"
		}
		name := match[2 : len(match)-1]
		if val, ok := lookup(name, depth); ok {
			return val
		}
		return match
	})
}
