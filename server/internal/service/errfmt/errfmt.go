// Package errfmt 提供面向终端用户的统一中文错误信息清洗与翻译能力，
// 避免将原始 Docker JSON、Go 网络/TLS 英文栈、PostgreSQL/Redis 底层英文报错或 GoFrame 英文校验语直接暴露给前端。
package errfmt

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

var (
	reHostPort     = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}:\d{1,5}\b`)
	reBindPort     = regexp.MustCompile(`(?i)bind for [^:\s]+:(\d{1,5})`)
	reDockerHexID  = regexp.MustCompile(`\s*\([a-f0-9]{16,64}\)`)
	reDockerJSON   = regexp.MustCompile(`\{\s*"message"\s*:\s*"((?:[^"\\]|\\.)*)"\s*\}`)
	reGFRequired   = regexp.MustCompile(`(?i)^the\s+([a-z0-9_.-]+)\s+field\s+is\s+required`)
	reGFMinMax     = regexp.MustCompile(`(?i)^the\s+([a-z0-9_.-]+)\s+value\s+.*?(?:must be|between|at least|at most|length)`)
	reGFRegex      = regexp.MustCompile(`(?i)^the\s+([a-z0-9_.-]+)\s+value\s+.*?(?:regex|format)`)
	reGFIn         = regexp.MustCompile(`(?i)^the\s+([a-z0-9_.-]+)\s+value\s+.*?(?:must be in|is not in acceptable range)`)
)

// Friendly 将任意 Go error 格式化为清晰易懂的中文提示。
func Friendly(err error) string {
	if err == nil {
		return ""
	}
	return FriendlyText(err.Error())
}

// FriendlyText 清洗并翻译错误文本，优先匹配常见底层英文报错；若已是干净中文业务提示则原样保留。
func FriendlyText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "操作失败，请稍后重试"
	}

	// 1. 剥离嵌套的 Docker Engine JSON 响应壳 {"message":"..."}
	s = unwrapDockerJSONMessage(s)
	s = reDockerHexID.ReplaceAllString(s, "")

	// 2. 提取最内层英文/底层原因并做精准中文翻译
	if translated := translateKnownError(s); translated != "" {
		// 若原错误前半段包含简短中文动作上下文（如「启动托管数据容器 fndeck-redis-kv-03 失败」），保留最贴近用户的那一句作为前缀
		if prefix := extractConciseChinesePrefix(s); prefix != "" && !strings.Contains(translated, prefix) {
			return prefix + "：" + translated
		}
		return translated
	}

	// 3. GoFrame 参数校验英文错误翻译
	if gfMsg := translateGoFrameValidation(s); gfMsg != "" {
		return gfMsg
	}

	// 4. 清理多余换行与过长尾部栈
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

// ExtractDockerMessage 从 Docker Engine HTTP 错误体中提取干净的人类可读错误文本。
func ExtractDockerMessage(body []byte) string {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return ""
	}
	var payload struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &payload) == nil && strings.TrimSpace(payload.Message) != "" {
		return FriendlyText(payload.Message)
	}
	return FriendlyText(trimmed)
}

func unwrapDockerJSONMessage(s string) string {
	if m := reDockerJSON.FindStringSubmatchIndex(s); len(m) == 4 {
		// 用标准 JSON 解析还原转义字符
		var payload struct {
			Message string `json:"message"`
		}
		if json.Unmarshal([]byte(s[m[0]:m[1]]), &payload) == nil && payload.Message != "" {
			return strings.TrimSpace(s[:m[0]]) + " " + payload.Message + " " + strings.TrimSpace(s[m[1]:])
		}
	}
	// 处理被截断未闭合的 {"message":"...
	if idx := strings.Index(s, `{"message":"`); idx >= 0 {
		rest := s[idx+len(`{"message":"`):]
		rest = strings.TrimRight(rest, `"} `)
		return strings.TrimSpace(s[:idx]) + " " + rest
	}
	return s
}

func translateKnownError(s string) string {
	low := strings.ToLower(s)
	addr := reHostPort.FindString(s)

	switch {
	// --- Docker 容器与镜像 ---
	case strings.Contains(low, "port is already allocate") || strings.Contains(low, "address already in use"):
		if m := reBindPort.FindStringSubmatch(s); len(m) == 2 {
			return fmt.Sprintf("宿主机端口 %s 已被其他服务占用，请更换未占用端口后重试", m[1])
		}
		if addr != "" {
			return fmt.Sprintf("宿主机地址 %s 端口已被占用，请更换未占用端口后重试", addr)
		}
		return "宿主机目标端口已被其他服务占用，请更换未占用端口后重试"

	case strings.Contains(low, "is already in use by container"):
		return "宿主机已存在同名容器，请更换节点名称或先清理宿主机上的旧容器"

	case strings.Contains(low, "pull access denied") || strings.Contains(low, "manifest unknown") || strings.Contains(low, "repository does not exist"):
		return "镜像拉取失败（镜像不存在或无拉取权限），请核对镜像名称或配置可用的镜像加速地址"

	case strings.Contains(low, "no space left on device"):
		return "目标服务器磁盘空间不足，请先清理宿主机磁盘后重试"

	case strings.Contains(low, "cannot connect to the docker daemon") || (strings.Contains(low, "docker.sock") && (strings.Contains(low, "no such file") || strings.Contains(low, "permission denied"))):
		return "无法连接宿主机 Docker 服务，请确认宿主机 Docker 正在运行且 Agent 已挂载 /var/run/docker.sock"

	case strings.Contains(low, "unknown command") || strings.Contains(low, "未知控制指令"):
		return "目标算力节点的 Agent 版本过旧不支持此操作，请先更新该节点的 fndeck-agent 镜像"

	// --- Redis 集群与认证 ---
	case strings.Contains(low, "can't forget myself") || strings.Contains(low, "cannot forget myself"):
		return "Redis 节点不允许移除自身（通常是容器的 --cluster-announce-ip 写成了其他机器 IP 导致，请修正后重启）"

	case strings.Contains(low, "can't forget my master"):
		return "不能移除当前节点正在跟随的主分片，请先将其切换角色或迁移槽位"

	case strings.Contains(low, "clusterdown"):
		return "Redis 分片集群当前不可用（主分片不足或未分配全部 16384 槽位，分片集群至少需要 3 个主分片）"

	case strings.Contains(low, "cluster support disabled"):
		return "目标 Redis 未开启 Cluster 集群模式，请改用分片集群配置重新启动"

	case strings.Contains(low, "wrongpass") || strings.Contains(low, "invalid username-password") || strings.Contains(low, "noauth"):
		return "Redis 密码认证失败，请核对连接密码是否正确"

	case strings.Contains(low, "node is not empty") || strings.Contains(low, "slot") && strings.Contains(low, "not empty"):
		return "该 Redis 节点仍包含数据或槽位，请清空数据或迁槽后再操作"

	case strings.Contains(low, "cluster has no nodes"):
		return "Redis 集群暂无可用主节点或尚未完成 16384 槽位分配，请检查集群是否已凑齐至少 3 个主节点并完成入群"

	// --- PostgreSQL ---
	case strings.Contains(low, "password authentication failed"):
		return "PostgreSQL 账号或密码认证失败，请核对连接凭据"

	case strings.Contains(low, "database ") && strings.Contains(low, "does not exist"):
		return "PostgreSQL 目标数据库不存在，请核对数据库名是否正确"

	case strings.Contains(low, "too many connections"):
		return "PostgreSQL 连接数已达上限，请调大最大连接数（max_connections）或减少并发连接"

	case strings.Contains(low, "read-only transaction"):
		return "当前连接的 PostgreSQL 为只读从库，不能执行写入操作"

	case strings.Contains(low, "ssl is not enabled"):
		return "目标 PostgreSQL 未开启 SSL 加密，请在连接串中使用 sslmode=disable"

	// --- 网络 / DNS / TLS ---
	case strings.Contains(low, "connection refused"):
		if addr != "" {
			return fmt.Sprintf("目标地址 %s 连接被拒绝（请确认容器已启动且端口已放行）", addr)
		}
		return "目标服务连接被拒绝（请确认服务已启动且端口已放行）"

	case strings.Contains(low, "no route to host") || strings.Contains(low, "network is unreachable"):
		if addr != "" {
			return fmt.Sprintf("无法路由到目标地址 %s（请确认两台机器在同一内网，不要填写 Docker 网桥 IP）", addr)
		}
		return "目标主机网络不可达（请确认机器间网络互通且不要填写 Docker 网桥 IP）"

	case strings.Contains(low, "certificate verify failed") || strings.Contains(low, "x509:"):
		return "TLS/HTTPS 证书校验失败（证书不匹配、已过期或缺少完整中间证书链），请检查证书或改用内网地址"

	case strings.Contains(low, "no such host"):
		return "域名解析失败（找不到目标主机），请检查地址拼写或改填 IP 地址"

	case strings.Contains(low, "i/o timeout") || strings.Contains(low, "context deadline exceeded") || strings.Contains(low, "tls handshake timeout") || strings.Contains(low, "client.timeout"):
		if addr != "" {
			return fmt.Sprintf("连接 %s 超时（请检查网络连通性、防火墙端口或目标服务负载）", addr)
		}
		return "连接或执行超时（请检查网络连通性、防火墙端口或稍后重试）"

	case strings.Contains(low, "connection reset by peer") || strings.Contains(low, "broken pipe"):
		return "网络连接被对端意外中断，请检查目标服务是否异常退出或代理配置是否正确"
	}

	return ""
}

// extractConciseChinesePrefix 从多层 gerror.Wrap 链中提取最简短、最贴近业务的中文动作描述（避免层层拼接超长废话）。
func extractConciseChinesePrefix(s string) string {
	// 切出第一个英文片段之前的中文部分
	parts := strings.Split(s, ":")
	var best string
	for _, p := range parts {
		seg := strings.TrimSpace(p)
		if seg == "" {
			continue
		}
		// 跳过纯英文或包含大量技术噪音的片段
		if !containsHan(seg) {
			break
		}
		// 跳过冗长的 Agent 兜底提示段，优先取更具体的动作（如「启动托管数据容器 xxx 失败」）
		if strings.Contains(seg, "若提示未知指令") {
			continue
		}
		if strings.HasPrefix(seg, "Agent 执行失败") {
			seg = strings.TrimSpace(strings.TrimPrefix(seg, "Agent 执行失败："))
			seg = strings.TrimSpace(strings.TrimPrefix(seg, "Agent 执行失败:"))
		}
		if seg != "" && len([]rune(seg)) <= 48 {
			best = seg
		}
	}
	return best
}

func containsHan(s string) bool {
	for _, r := range s {
		if r >= 0x4e00 && r <= 0x9fff {
			return true
		}
	}
	return false
}

func translateGoFrameValidation(s string) string {
	if m := reGFRequired.FindStringSubmatch(s); len(m) == 2 {
		return fmt.Sprintf("必填参数「%s」不能为空", m[1])
	}
	// 注意：GoFrame 的 regex 报错文本包含 "must be in regex ..."，必须优先于 reGFIn 匹配，避免被误译为枚举范围错误
	if m := reGFRegex.FindStringSubmatch(s); len(m) == 2 {
		return fmt.Sprintf("参数「%s」格式不符合要求（标识仅支持小写字母、数字和短横线）", m[1])
	}
	if m := reGFIn.FindStringSubmatch(s); len(m) == 2 {
		return fmt.Sprintf("参数「%s」取值不在允许范围内", m[1])
	}
	if m := reGFMinMax.FindStringSubmatch(s); len(m) == 2 {
		return fmt.Sprintf("参数「%s」长度或数值超出允许范围", m[1])
	}
	return ""
}
