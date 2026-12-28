// Package selfupdate 为 fndeck-agent 与 fndeck-gateway 提供共享的容器/K8s 自更新引擎。
// 核心特性：
//  1. 自动识别当前运行容器镜像，默认保留原有镜像仓库前缀（如国内加速源 ghcr.nju.edu.cn 或私有仓库），绝不误切源；
//  2. Docker 模式通过短命 Helper 容器（AutoRemove）原子停旧、重命名备份、原配置拉新并校验存活，新容器异常自动秒级回滚；
//  3. 仅替换自身控制进程容器，全程不触碰任何业务应用容器与托管数据卷；
//  4. K3s/K8s 模式直接通过集群内 API Patch Deployment，实现原生零停机滚动升级。
package selfupdate

import (
	"context"
	"regexp"
	"strings"
)

const (
	MethodNone   = "none"
	MethodDocker = "docker"
	MethodK8s    = "k3s"

	StatusUpdating    = "updating"
	StatusUpToDate    = "up_to_date"
	StatusUnsupported = "unsupported"
)

// Capability 描述当前 Agent / Gateway 实例具备的自更新能力与运行镜像元信息。
type Capability struct {
	Capable      bool   `json:"capable"`
	Method       string `json:"method"`        // docker / k3s / none
	RunningImage string `json:"running_image"` // 当前运行的完整镜像引用
	ContainerID  string `json:"container_id,omitempty"`
	Hint         string `json:"hint,omitempty"` // 不支持时的原因说明
}

// Request 描述 Hub 下发给 Agent / Gateway 的自更新指令参数。
type Request struct {
	TargetImage   string `json:"target_image,omitempty"`   // 可选：显式覆盖目标镜像引用
	TargetVersion string `json:"target_version,omitempty"` // 可选：目标语义版本号（如 0.5.2）
	TargetCommit  string `json:"target_commit,omitempty"`  // 可选：目标构建短 Commit
	ForcePull     bool   `json:"force_pull,omitempty"`     // 默认强制向仓库拉取最新清单
	ForceRestart  bool   `json:"force_restart,omitempty"`  // 即使镜像 Digest 相同也强制重建重启
	Reason        string `json:"reason,omitempty"`         // 触发原因（auto / manual）
}

// Result 描述 Agent / Gateway 执行自更新指令的即时回执。
type Result struct {
	Status      string `json:"status"` // updating / up_to_date / unsupported
	Method      string `json:"method"`
	Message     string `json:"message"`
	OldImage    string `json:"old_image,omitempty"`
	TargetImage string `json:"target_image,omitempty"`
	OldImageID  string `json:"old_image_id,omitempty"`
	NewImageID  string `json:"new_image_id,omitempty"`
}

// Options 描述单个组件（Agent / Gateway）的运行时自更新环境配置。
type Options struct {
	Component         string // "agent" 或 "gateway"
	UID               string // 节点 UID 或网关 UID（用于兜底容器识别）
	DockerSocket      string // Docker Socket 路径或 HTTP 地址（默认 /var/run/docker.sock）
	BinaryPath        string // 容器内二进制绝对路径（如 /app/fndeck-agent 或 /app/fndeck-gateway）
	DefaultImage      string // 未识别到自身镜像时的兜底默认镜像
	DefaultK8sDeploy  string // K8s 模式默认 Deployment 名（如 fndeck-agent / fndeck-gateway）
	PreUpdateDrainFn  func() // 可选：触发替换前回调（如网关提前进入排空状态）
	KubeAPIServer     string // 可选：显式指定 K8s API 地址
	KubeBearerToken   string // 可选：显式指定 K8s Token
	KubeInsecureTLS   bool
}

var semverTagPattern = regexp.MustCompile(`^v?\d+\.\d+\.\d+([.-][0-9A-Za-z.-]+)?$`)

// NormalizeImageRef 补齐缺失标签的镜像引用，避免 Docker API 拉取全量历史标签。
func NormalizeImageRef(raw string) string {
	ref := strings.TrimSpace(raw)
	if ref == "" || strings.Contains(ref, "@") {
		return ref
	}
	lastSlash := strings.LastIndex(ref, "/")
	lastColon := strings.LastIndex(ref, ":")
	if lastColon <= lastSlash {
		return ref + ":latest"
	}
	return ref
}

// ResolveTargetImage 推导本次自更新的目标镜像：
//  1. 若显式指定 requestedImage，直接使用并规范化；
//  2. 若当前容器已记录镜像 currentImage，严格保留原仓库前缀（如 ghcr.nju.edu.cn/ayflying/fndeck-agent），
//     若当前标签是固定语义版本（如 :0.5.1）且指定了新的 targetVersion（如 0.5.2），仅更新版本号标签；
//     若当前使用 :latest 或滚动标签，保持原标签不变以便拉取最新 Digest；
//  3. 若均为空，回退 defaultImage。
func ResolveTargetImage(currentImage, requestedImage, targetVersion, defaultImage string) string {
	if req := strings.TrimSpace(requestedImage); req != "" {
		return NormalizeImageRef(req)
	}
	cur := strings.TrimSpace(currentImage)
	if cur != "" {
		// 固定 digest 引用改为对应仓库的 :latest 或目标版本
		if atIdx := strings.Index(cur, "@"); atIdx > 0 {
			repo := cur[:atIdx]
			if tv := strings.TrimPrefix(strings.TrimSpace(targetVersion), "v"); tv != "" {
				return repo + ":" + tv
			}
			return repo + ":latest"
		}
		cur = NormalizeImageRef(cur)
		lastSlash := strings.LastIndex(cur, "/")
		lastColon := strings.LastIndex(cur, ":")
		if lastColon > lastSlash {
			repo := cur[:lastColon]
			tag := cur[lastColon+1:]
			tv := strings.TrimPrefix(strings.TrimSpace(targetVersion), "v")
			if tv != "" && semverTagPattern.MatchString(tag) {
				if strings.HasPrefix(tag, "v") {
					return repo + ":v" + tv
				}
				return repo + ":" + tv
			}
		}
		return cur
	}
	return NormalizeImageRef(defaultImage)
}

// NeedsUpdate 判定远端 Agent 或 Gateway 是否落后于当前 Hub 版本/构建提交。
// 规则：
//  1. 语义版本号不同（双方均非空且非 dev）→ 需要更新；
//  2. Hub 注入了构建短 Commit 时：若远端 Commit 非空且与 Hub 不同，或远端为无 Commit 的旧构建（但版本号非空）→ 需要更新；
//  3. 本地开发模式（Hub Commit 为空且版本号一致）→ 不触发无效更新。
func NeedsUpdate(peerVersion, peerCommit, hubVersion, hubCommit string) bool {
	pv := strings.TrimPrefix(strings.TrimSpace(peerVersion), "v")
	hv := strings.TrimPrefix(strings.TrimSpace(hubVersion), "v")
	pc := strings.ToLower(strings.TrimSpace(peerCommit))
	hc := strings.ToLower(strings.TrimSpace(hubCommit))

	if hv == "" || hv == "dev" {
		return false
	}
	if pv == "" {
		// 极老版本 Agent 从未上报版本号，默认判定可更新
		return true
	}
	if pv != hv {
		return true
	}
	if hc != "" && pc != hc {
		return true
	}
	return false
}

// Manager 封装单个 Agent 或 Gateway 实例的自更新探测与触发入口。
type Manager struct {
	opts Options
}

// NewManager 创建自更新管理器。
func NewManager(opts Options) *Manager {
	if strings.TrimSpace(opts.DockerSocket) == "" {
		opts.DockerSocket = "/var/run/docker.sock"
	}
	return &Manager{opts: opts}
}

// DetectCapability 实时探测当前进程所在环境是否支持自更新（优先 Docker Socket，其次 K8s 集群内 Deployment）。
func (m *Manager) DetectCapability(ctx context.Context) Capability {
	if capDocker, ok := detectDockerCapability(ctx, m.opts); ok {
		return capDocker
	}
	if capK8s, ok := detectK8sCapability(ctx, m.opts); ok {
		return capK8s
	}
	hint := "未检测到可用的 /var/run/docker.sock 容器套接字"
	if m.opts.Component == "gateway" {
		hint = "未挂载 /var/run/docker.sock，请在网关容器编排中添加 - /var/run/docker.sock:/var/run/docker.sock 以开启一键与自动更新"
	}
	return Capability{
		Capable: false,
		Method:  MethodNone,
		Hint:    hint,
	}
}

// Trigger 执行自更新（根据运行环境自动路由至 Docker Helper 容器替换或 K8s Deployment RollingUpdate）。
func (m *Manager) Trigger(ctx context.Context, req Request) (*Result, error) {
	capInfo := m.DetectCapability(ctx)
	if !capInfo.Capable {
		return &Result{
			Status:  StatusUnsupported,
			Method:  MethodNone,
			Message: capInfo.Hint,
		}, nil
	}
	if m.opts.PreUpdateDrainFn != nil {
		m.opts.PreUpdateDrainFn()
	}
	switch capInfo.Method {
	case MethodDocker:
		return triggerDockerSelfUpdate(ctx, m.opts, capInfo, req)
	case MethodK8s:
		return triggerK8sSelfUpdate(ctx, m.opts, capInfo, req)
	default:
		return &Result{
			Status:  StatusUnsupported,
			Method:  MethodNone,
			Message: capInfo.Hint,
		}, nil
	}
}
