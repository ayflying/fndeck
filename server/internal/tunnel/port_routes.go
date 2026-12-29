package tunnel

import (
	"encoding/json"
	"path"
	"sort"
	"strings"
	"unicode"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
)

const (
	// MaxPortRoutesPerRelease 限制单个镜像版本最多声明的路径端口映射条数，防止恶意配置耗尽宿主机本地回环端口。
	MaxPortRoutesPerRelease = 32
	maxPortRoutePathLength  = 256
)

// PortRoute 定义自定义镜像单容器多端口的路径前缀转发规则（仅纯 Docker 节点生效）。
// 采用最纯粹的“路径前缀 -> 容器端口”映射：前端静态页面命中优先，未命中则按最长路径前缀转发至对应容器端口，其余流量走主端口。
type PortRoute struct {
	Path string `json:"path"` // 路径前缀（规范化为以 "/" 开头，非根路径去除尾部 "/"，如 "/api"、"/ws"）
	Port int    `json:"port"` // 容器内监听的目标端口（1~65535）
}

// NormalizePortRoutes 校验并规范化路径端口映射列表：
//   - 放宽用户自由配置，仅执行保障平台稳定性的最小安全护栏（条数上限、合法路径、有效端口、去重校验）；
//   - 返回结果按路径长度降序（同等长度按字典序）稳定排序，保证最长前缀优先与边缘快照哈希确定性。
func NormalizePortRoutes(in []PortRoute) ([]PortRoute, error) {
	if len(in) == 0 {
		return nil, nil
	}
	if len(in) > MaxPortRoutesPerRelease {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "路径端口映射最多支持配置 %d 条", MaxPortRoutesPerRelease)
	}
	out := make([]PortRoute, 0, len(in))
	seenPath := make(map[string]struct{}, len(in))
	for i, item := range in {
		rawPath := strings.TrimSpace(item.Path)
		if rawPath == "" {
			return nil, gerror.NewCodef(gcode.CodeValidationFailed, "第 %d 条路径端口映射缺少 path", i+1)
		}
		if len(rawPath) > maxPortRoutePathLength {
			return nil, gerror.NewCodef(gcode.CodeValidationFailed, "路径 %q 长度不能超过 %d 字符", rawPath, maxPortRoutePathLength)
		}
		if !strings.HasPrefix(rawPath, "/") {
			return nil, gerror.NewCodef(gcode.CodeValidationFailed, "路径 %q 必须以 / 开头", rawPath)
		}
		for _, r := range rawPath {
			if unicode.IsSpace(r) || unicode.IsControl(r) || r == '?' || r == '#' {
				return nil, gerror.NewCodef(gcode.CodeValidationFailed, "路径 %q 不能包含空白、控制字符或查询/锚点符号", rawPath)
			}
		}
		if hasDotDotSegment(rawPath) {
			return nil, gerror.NewCodef(gcode.CodeValidationFailed, "路径 %q 不能包含 .. 路径穿越段", rawPath)
		}
		cleanPath := path.Clean(rawPath)
		if cleanPath != "/" {
			cleanPath = strings.TrimRight(cleanPath, "/")
		}
		if item.Port < 1 || item.Port > 65535 {
			return nil, gerror.NewCodef(gcode.CodeValidationFailed, "路径 %q 的目标端口必须在 1-65535 之间", cleanPath)
		}
		if _, dup := seenPath[cleanPath]; dup {
			return nil, gerror.NewCodef(gcode.CodeValidationFailed, "路径端口映射存在重复路径：%s", cleanPath)
		}
		seenPath[cleanPath] = struct{}{}
		out = append(out, PortRoute{
			Path: cleanPath,
			Port: item.Port,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].Path) != len(out[j].Path) {
			return len(out[i].Path) > len(out[j].Path)
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

func hasDotDotSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// MarshalPortRoutesJSON 将路径端口映射序列化为持久化 JSON 字符串（为空时返回空串）。
func MarshalPortRoutesJSON(routes []PortRoute) string {
	if len(routes) == 0 {
		return ""
	}
	b, err := json.Marshal(routes)
	if err != nil {
		return ""
	}
	return string(b)
}

// ParsePortRoutesJSON 从数据库 JSON 字符串解析并容错恢复路径端口映射列表。
func ParsePortRoutesJSON(raw string) []PortRoute {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var list []PortRoute
	if err := json.Unmarshal([]byte(raw), &list); err != nil || len(list) == 0 {
		return nil
	}
	norm, err := NormalizePortRoutes(list)
	if err != nil {
		return nil
	}
	return norm
}

// MatchPortRoute 按“最长路径前缀优先 + 路径段边界匹配”从规则表中解析目标容器端口。
// 命中返回 (port, true)；未命中返回 (0, false)，调用方回落容器主端口。
func MatchPortRoute(routes []PortRoute, reqPath string) (int, bool) {
	if len(routes) == 0 {
		return 0, false
	}
	cleanReq := path.Clean("/" + strings.TrimSpace(reqPath))
	var (
		bestPort = 0
		bestLen  = -1
	)
	for _, r := range routes {
		if r.Port < 1 || r.Port > 65535 || r.Path == "" {
			continue
		}
		if matchPathPrefixBoundary(cleanReq, r.Path) && len(r.Path) > bestLen {
			bestLen = len(r.Path)
			bestPort = r.Port
		}
	}
	if bestPort > 0 {
		return bestPort, true
	}
	return 0, false
}

// MatchesCustomPortRoutePrefix 判断规范化请求路径是否命中非根路径的自定义端口前缀（如 /ws、/admin）。
// 用于静态站 SPA 回退判断：真实静态文件始终最高优先，但 SPA 的 index.html 兜底不应吞掉已配置的非根后端端口路径。
func MatchesCustomPortRoutePrefix(routes []PortRoute, cleanReq string) bool {
	if len(routes) == 0 {
		return false
	}
	for _, r := range routes {
		if r.Path == "" || r.Path == "/" || r.Port < 1 || r.Port > 65535 {
			continue
		}
		if matchPathPrefixBoundary(cleanReq, r.Path) {
			return true
		}
	}
	return false
}

func matchPathPrefixBoundary(cleanReq, prefix string) bool {
	if prefix == "/" {
		return true
	}
	p := strings.TrimRight(prefix, "/")
	if p == "" {
		return true
	}
	return cleanReq == p || strings.HasPrefix(cleanReq, p+"/")
}

// CollectUniqueContainerPorts 汇总容器需要暴露的全部唯一端口列表（主端口恒位于首位，其后按升序排列附加端口）。
func CollectUniqueContainerPorts(primaryPort int, routes []PortRoute) []int {
	if primaryPort <= 0 || primaryPort > 65535 {
		primaryPort = 8080
	}
	seen := map[int]struct{}{primaryPort: {}}
	extras := make([]int, 0, len(routes))
	for _, r := range routes {
		if r.Port < 1 || r.Port > 65535 {
			continue
		}
		if _, ok := seen[r.Port]; ok {
			continue
		}
		seen[r.Port] = struct{}{}
		extras = append(extras, r.Port)
	}
	sort.Ints(extras)
	res := make([]int, 0, 1+len(extras))
	res = append(res, primaryPort)
	res = append(res, extras...)
	return res
}
