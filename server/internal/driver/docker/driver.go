// Package docker 实现面向纯 Docker / NAS / 边缘单机的轻量云函数驱动。
// 核心特性：
// 1. 直接对接 Docker Engine HTTP API（Unix Socket 或 TCP），二进制零重型 SDK 膨胀；
// 2. 基于 singleflight 的 0↔1 并发防雪崩冷启动唤醒与空闲自动停止；
// 3. 强制容器资源硬上限、只读根文件系统、降权与独立隔离网段；
// 4. 按 runtime + deps_hash 缓存第三方依赖，命中时秒级启动。
package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"golang.org/x/sync/singleflight"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/driver"
	"github.com/ayflying/fndeck/server/internal/service/errfmt"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	defaultNetworkName = "fndeck-apps"
	defaultNodeImage   = "ayflying/fndeck-runtime-node:latest"
	defaultBunImage    = "ayflying/fndeck-runtime-bun:latest"
	defaultPythonImage = "ayflying/fndeck-runtime-python:latest"
)

func resolveCodeRuntimeImage(rt string) string {
	switch rt {
	case consts.RuntimeNode:
		return envOrDefault("FNDECK_RUNTIME_NODE_IMAGE", defaultNodeImage)
	case consts.RuntimeBun:
		return envOrDefault("FNDECK_RUNTIME_BUN_IMAGE", defaultBunImage)
	default:
		return envOrDefault("FNDECK_RUNTIME_PYTHON_IMAGE", defaultPythonImage)
	}
}

type managedApp struct {
	spec     tunnel.ReleaseSpec
	imageRef string
	codeDir  string
	depsDir  string
	replicas []*managedReplica
	nextSeq  int
}

// Driver 为纯 Docker 节点驱动实现。
type Driver struct {
	nodeUID     string
	socketPath  string
	workDir     string
	hostWorkDir string // 供宿主机 Docker 挂载给函数容器的真实源路径（自动适配命名储存卷与宿主机绑定目录）
	hubWSURL    string // Agent 自身连接 Hub 的 WebSocket 地址，用于推导同链路最优直连 HTTP 下载地址
	httpClient  *http.Client
	apiBase     string

	mu            sync.RWMutex
	apps          map[int64]*managedApp
	deployLocksMu sync.Mutex
	deployLocks   map[int64]*sync.Mutex
	wakeGroup     singleflight.Group
	scaleGroup    singleflight.Group // 合并并发单机自动扩容请求，防止瞬时并发洪峰过度拉起容器
	depsGroup     singleflight.Group // 合并相同依赖哈希的并发装包请求，消除多应用同时发版的缓存目录竞态
	stopCh        chan struct{}
}

// Config 定义 Docker 驱动初始化参数。
type Config struct {
	NodeUID    string // 算力节点唯一标识（自动注入容器环境变量 FNDECK_NODE_UID）
	SocketPath string // Unix socket 路径（如 /var/run/docker.sock）或 http://127.0.0.1:2375
	WorkDir    string // 代码包与依赖缓存宿主机目录（如 /var/lib/fndeck）
	HubWSURL   string // 可选：Agent 连接 Hub 的 WebSocket 地址（优先走 P2P/本机 HTTP 直连拉包）
}

// New 创建纯 Docker 驱动实例。
func New(cfg Config) *Driver {
	sock := strings.TrimSpace(cfg.SocketPath)
	if sock == "" {
		sock = "/var/run/docker.sock"
	}
	workDir := strings.TrimSpace(cfg.WorkDir)
	if workDir == "" {
		workDir = filepath.Join(os.TempDir(), "fndeck-agent")
	}

	var (
		transport *http.Transport
		apiBase   string
	)
	if strings.HasPrefix(sock, "http://") || strings.HasPrefix(sock, "https://") {
		apiBase = strings.TrimRight(sock, "/")
		transport = &http.Transport{MaxIdleConns: 16}
	} else {
		apiBase = "http://docker"
		transport = &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sock)
			},
		}
	}

	return &Driver{
		nodeUID:     strings.TrimSpace(cfg.NodeUID),
		socketPath:  sock,
		workDir:     workDir,
		hostWorkDir: workDir,
		hubWSURL:    strings.TrimSpace(cfg.HubWSURL),
		httpClient:  &http.Client{Transport: transport, Timeout: 60 * time.Second},
		apiBase:     apiBase,
		apps:        make(map[int64]*managedApp),
		stopCh:      make(chan struct{}),
	}
}

// Start 确保隔离网络与缓存目录就绪，自动解析宿主机储存卷/挂载源路径，并启动后台空闲休眠回收协程。
func (d *Driver) Start(ctx context.Context) error {
	_ = os.MkdirAll(filepath.Join(d.workDir, "apps"), 0o755)
	_ = os.MkdirAll(filepath.Join(d.workDir, "deps-cache"), 0o755)
	d.resolveHostWorkDir(ctx)
	_ = d.ensureNetwork(ctx)
	go d.idleReaperLoop()
	return nil
}

// resolveHostWorkDir 在容器化运行 Agent（Docker-out-of-Docker）时，通过 docker.sock 自检自身容器在 workDir 上的挂载源，
// 自动将命名储存卷（如 fndeck_work:/var/lib/fndeck）或自定义宿主机目录解析为真实宿主机路径，
// 使拉起的用户函数容器与装包容器无缝挂载代码和依赖缓存。
func (d *Driver) resolveHostWorkDir(ctx context.Context) {
	target := filepath.Clean(d.workDir)
	if target == "" || target == "." {
		return
	}
	inspectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	// 1. 优先从 Linux /proc/self/mountinfo 提取自身 64 位容器 ID（兼容 network_mode: host）
	if selfID := detectSelfContainerID(); selfID != "" {
		if src, mType, ok := d.inspectMountSource(inspectCtx, selfID, target); ok {
			d.hostWorkDir = src
			fmt.Printf("Docker 工作目录宿主机映射已解析：container=%s -> host=%s (%s)\n", target, src, mType)
			return
		}
	}

	// 2. 兜底扫描运行中容器列表，按 FNDECK_NODE_UID 或挂载目标匹配当前 Agent 容器
	nodeUID := strings.TrimSpace(os.Getenv("FNDECK_NODE_UID"))
	code, raw, err := d.dockerJSON(inspectCtx, http.MethodGet, "/containers/json", nil)
	if err != nil || code != http.StatusOK {
		return
	}
	var list []struct {
		ID     string   `json:"Id"`
		Image  string   `json:"Image"`
		Names  []string `json:"Names"`
		Mounts []struct {
			Type        string `json:"Type"`
			Source      string `json:"Source"`
			Destination string `json:"Destination"`
		} `json:"Mounts"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return
	}
	for _, c := range list {
		matchedName := strings.Contains(strings.ToLower(c.Image), "fndeck-agent")
		for _, n := range c.Names {
			if strings.Contains(strings.ToLower(n), "fndeck-agent") {
				matchedName = true
			}
			if nodeUID != "" && len(nodeUID) >= 6 && strings.HasSuffix(n, nodeUID[len(nodeUID)-6:]) {
				matchedName = true
			}
		}
		if !matchedName {
			continue
		}
		for _, m := range c.Mounts {
			if filepath.Clean(m.Destination) == target && strings.TrimSpace(m.Source) != "" {
				d.hostWorkDir = m.Source
				fmt.Printf("Docker 工作目录宿主机映射已解析：container=%s -> host=%s (%s)\n", target, m.Source, m.Type)
				return
			}
		}
	}
}

func (d *Driver) inspectMountSource(ctx context.Context, containerID, target string) (source, mountType string, ok bool) {
	code, raw, err := d.dockerJSON(ctx, http.MethodGet, "/containers/"+containerID+"/json", nil)
	if err != nil || code != http.StatusOK {
		return "", "", false
	}
	var info struct {
		Mounts []struct {
			Type        string `json:"Type"`
			Source      string `json:"Source"`
			Destination string `json:"Destination"`
		} `json:"Mounts"`
	}
	if json.Unmarshal(raw, &info) != nil {
		return "", "", false
	}
	for _, m := range info.Mounts {
		if filepath.Clean(m.Destination) == target && strings.TrimSpace(m.Source) != "" {
			return m.Source, m.Type, true
		}
	}
	return "", "", false
}

// detectSelfContainerID 从 Linux /proc/self/mountinfo 或 /proc/self/cgroup 提取当前容器 64 位 ID。
func detectSelfContainerID() string {
	for _, p := range []string{"/proc/self/mountinfo", "/proc/self/cgroup"} {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if id := extractContainerIDFromProcText(string(data)); id != "" {
			return id
		}
	}
	return ""
}

func extractContainerIDFromProcText(text string) string {
	for _, line := range strings.Split(text, "\n") {
		for _, marker := range []string{"/docker/containers/", "/containers/", "docker-"} {
			idx := strings.Index(line, marker)
			if idx < 0 {
				continue
			}
			rest := line[idx+len(marker):]
			if len(rest) >= 64 && isHexString(rest[:64]) {
				return rest[:64]
			}
		}
	}
	return ""
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return len(s) > 0
}

// toHostPath 将容器内 workDir 下的路径映射为宿主机真实路径，供宿主机 Docker 挂载进用户函数或装包容器。
func (d *Driver) toHostPath(containerPath string) string {
	if containerPath == "" || d.hostWorkDir == "" || d.hostWorkDir == d.workDir {
		return containerPath
	}
	rel, err := filepath.Rel(d.workDir, containerPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		return containerPath
	}
	return strings.TrimRight(d.hostWorkDir, "/") + "/" + filepath.ToSlash(rel)
}

// Stop 停止后台空闲休眠回收协程。
func (d *Driver) Stop(_ context.Context) error {
	select {
	case <-d.stopCh:
	default:
		close(d.stopCh)
	}
	return nil
}

// SetActiveHubWSURL 在 Agent 建连或故障转移至新 Hub 后刷新当前直连下载基准地址。
func (d *Driver) SetActiveHubWSURL(wsURL string) {
	wsURL = strings.TrimSpace(wsURL)
	if wsURL == "" {
		return
	}
	d.mu.Lock()
	d.hubWSURL = wsURL
	d.mu.Unlock()
}

func (d *Driver) activeHubWSURL() string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.hubWSURL
}

// HandleApplyRelease 下载代码包、处理依赖哈希缓存、按安全参数重建容器并根据 min_scale 决定是否立即常驻启动。
func (d *Driver) HandleApplyRelease(ctx context.Context, spec tunnel.ReleaseSpec) (*tunnel.ApplyReleaseResult, error) {
	var (
		codeDir      string
		depsDir      string
		depsCacheHit bool
		buildLogs    strings.Builder
		imageRef     = spec.ImageRef
	)

	if spec.Mode == consts.AppModeCode {
		imageRef = resolveCodeRuntimeImage(spec.Runtime)
	} else {
		imageRef = normalizeImageRef(imageRef)
	}
	// 创建容器或构建依赖层前确保目标运行时/自定义镜像已在本地就绪（缺失时自动拉取；自定义镜像版本更新按 PullAlways 拉取最新清单）
	pulled, err := d.ensureImageWithPolicy(ctx, imageRef, spec.PullAlways)
	if err != nil {
		return nil, err
	}
	if pulled {
		buildLogs.WriteString("已拉取目标镜像：" + imageRef + "\n")
	}

	if spec.Mode == consts.AppModeCode {
		codeDir = filepath.Join(d.workDir, "apps", fmt.Sprintf("app-%d-v%d", spec.AppID, spec.VersionNo))
		// 优先基于 Agent 自身已连通的 HubWSURL 推导直连 HTTP 下载地址（如 P2P 内网 IP 或本机回环），
		// 走独立 HTTP 连接流式拉取与校验，既绕开慢速 FRP 公网转发，也不占用 WS 控制隧道带宽。
		downloadURL := driver.ResolveArtifactDownloadURL(d.activeHubWSURL(), spec.ArtifactURL)
		if err := driver.DownloadAndExtractBundle(ctx, downloadURL, spec.ArtifactSHA256, codeDir); err != nil {
			return nil, err
		}
		buildLogs.WriteString("代码包下载并校验解压完成\n")

		depsHash := strings.TrimSpace(spec.DepsHash)
		if depsHash != "" {
			depsDir = filepath.Join(d.workDir, "deps-cache", fmt.Sprintf("%s-%s", spec.Runtime, depsHash[:min(16, len(depsHash))]))
			var depsLogs string
			depsCacheHit, depsLogs, err = d.ensureDepsLayerAtomic(ctx, imageRef, spec.Runtime, codeDir, depsDir)
			buildLogs.WriteString(depsLogs)
			if err != nil {
				return nil, err
			}
		}
	}

	d.syncEgressForSpec(ctx, spec)

	// 严格“先启新、健康就绪再停旧”的多实例逐个滚动更新（maxSurge=1, maxUnavailable=0）
	status, replicas, rollSummary, rollErr := d.rollingUpdateApp(ctx, spec, imageRef, codeDir, depsDir)
	if rollErr != nil {
		return nil, rollErr
	}
	if rollSummary != "" {
		buildLogs.WriteString(rollSummary + "\n")
	}
	// 清理 Agent 重启后残留的同应用孤儿历史容器（st.replicas 仍追踪正在排空的旧副本，绝不会误杀排空中容器）
	d.cleanupOrphanAppContainers(ctx, spec.AppID)

	// 容器重建成功后清理该应用超出上限的旧版本解压目录，避免宿主机磁盘持续增长
	if spec.Mode == consts.AppModeCode {
		pruneAppCodeDirs(filepath.Join(d.workDir, "apps"), spec.AppID, codeDir, consts.MaxRetainedAppVersions)
	}

	return &tunnel.ApplyReleaseResult{
		Status:       status,
		Replicas:     replicas,
		DepsCacheHit: depsCacheHit,
		BuildLogs:    buildLogs.String(),
	}, nil
}

// HandleDeleteApp 停止并删除该应用的全部副本容器及本地代码目录。
func (d *Driver) HandleDeleteApp(ctx context.Context, req tunnel.DeleteAppRequest) error {
	d.mu.Lock()
	st := d.apps[req.AppID]
	delete(d.apps, req.AppID)
	d.mu.Unlock()

	var firstErr error
	if st != nil {
		for _, r := range st.replicas {
			if err := d.removeContainer(ctx, r.containerName); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	// 兜底清理历史单容器命名与任何残留孤儿副本容器
	_ = d.removeContainer(ctx, fmt.Sprintf("fndeck-app-%d", req.AppID))
	d.cleanupOrphanAppContainers(ctx, req.AppID)
	removeAllAppCodeDirs(filepath.Join(d.workDir, "apps"), req.AppID)
	return firstErr
}

// pruneAppCodeDirs 清理指定应用在本地 apps/ 目录下超出 maxKeep 个的旧版本代码解压目录（绝不删除当前挂载的 keepDir）。
func pruneAppCodeDirs(appsRoot string, appID int64, keepDir string, maxKeep int) {
	if maxKeep <= 0 || appID <= 0 {
		return
	}
	entries, err := os.ReadDir(appsRoot)
	if err != nil {
		return
	}
	prefix := fmt.Sprintf("app-%d-v", appID)
	type verDir struct {
		ver  int
		path string
	}
	var dirs []verDir
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		v, pErr := strconv.Atoi(strings.TrimPrefix(e.Name(), prefix))
		if pErr != nil {
			continue
		}
		dirs = append(dirs, verDir{ver: v, path: filepath.Join(appsRoot, e.Name())})
	}
	if len(dirs) <= maxKeep {
		return
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].ver > dirs[j].ver })

	keepClean := filepath.Clean(keepDir)
	kept := make(map[string]struct{}, maxKeep)
	if keepDir != "" {
		for _, item := range dirs {
			if filepath.Clean(item.path) == keepClean {
				kept[item.path] = struct{}{}
				break
			}
		}
	}
	for _, item := range dirs {
		if len(kept) >= maxKeep {
			break
		}
		kept[item.path] = struct{}{}
	}
	for _, item := range dirs {
		if _, ok := kept[item.path]; ok {
			continue
		}
		_ = os.RemoveAll(item.path)
	}
}

// removeAllAppCodeDirs 在删除应用时清理宿主机该应用残留的全部本地代码版本目录。
func removeAllAppCodeDirs(appsRoot string, appID int64) {
	if appID <= 0 {
		return
	}
	entries, err := os.ReadDir(appsRoot)
	if err != nil {
		return
	}
	prefix := fmt.Sprintf("app-%d-v", appID)
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), prefix) {
			_ = os.RemoveAll(filepath.Join(appsRoot, e.Name()))
		}
	}
}

// HandleGetLogs 从 Docker Engine 拉取最近 N 行容器标准输出与错误日志（支持多副本汇总或按 instance 精确筛选）。
func (d *Driver) HandleGetLogs(ctx context.Context, req tunnel.GetLogsRequest) (*tunnel.GetLogsResult, error) {
	lines := req.Lines
	if lines <= 0 {
		lines = 100
	}
	targets := d.resolveLogTargets(req.AppID, strings.TrimSpace(req.Instance))
	if len(targets) == 0 {
		targets = []logTarget{{instanceID: "", containerName: fmt.Sprintf("fndeck-app-%d", req.AppID)}}
	}
	out := make([]string, 0, lines)
	perContainer := lines
	if len(targets) > 1 {
		perContainer = max(20, lines/len(targets))
	}
	for _, tgt := range targets {
		endpoint := fmt.Sprintf("%s/containers/%s/logs?stdout=1&stderr=1&tail=%d", d.apiBase, tgt.containerName, perContainer)
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			continue
		}
		resp, err := d.httpClient.Do(httpReq)
		if err != nil {
			continue
		}
		if resp.StatusCode == http.StatusNotFound {
			_ = resp.Body.Close()
			continue
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		decoded := stripDockerLogFrames(raw)
		if strings.TrimSpace(decoded) == "" {
			continue
		}
		for _, ln := range strings.Split(strings.TrimRight(decoded, "\n"), "\n") {
			if len(targets) > 1 && tgt.instanceID != "" {
				out = append(out, "["+tgt.instanceID+"] "+ln)
			} else {
				out = append(out, ln)
			}
		}
	}
	if len(out) > lines {
		out = out[len(out)-lines:]
	}
	return &tunnel.GetLogsResult{Lines: out}, nil
}

type logTarget struct {
	instanceID    string
	containerName string
}

func (d *Driver) resolveLogTargets(appID int64, filterInstance string) []logTarget {
	d.mu.RLock()
	defer d.mu.RUnlock()
	st := d.apps[appID]
	if st == nil || len(st.replicas) == 0 {
		return nil
	}
	out := make([]logTarget, 0, len(st.replicas))
	for _, r := range st.replicas {
		if filterInstance != "" && r.instanceID != filterInstance {
			continue
		}
		out = append(out, logTarget{instanceID: r.instanceID, containerName: r.containerName})
	}
	return out
}

// HandleProxyStream 承接隧道转发的七层 HTTP/WebSocket 流量：
// 支持显式 InstanceID 定向、StickyKey 同机一致性哈希、默认最少连接副本选择以及单容器多端口 TargetPort 分发，
// 同时维护精确活跃连接计数保护在线长连接不被回收。
func (d *Driver) HandleProxyStream(ctx context.Context, hdr tunnel.ProxyHeader, stream net.Conn, buffered io.Reader) error {
	rep, err := d.selectOrScaleReplica(ctx, hdr.AppID, strings.TrimSpace(hdr.InstanceID), strings.TrimSpace(hdr.StickyKey))
	if err != nil {
		return err
	}
	targetPort := rep.resolveHostPort(hdr.TargetPort)

	rep.activeConns.Add(1)
	defer func() {
		rep.activeConns.Add(-1)
		d.mu.Lock()
		rep.lastActiveAt = time.Now()
		d.mu.Unlock()
	}()

	upstream, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", targetPort), 5*time.Second)
	if err != nil {
		return gerror.Wrap(err, "连接本地应用容器端口失败")
	}
	return driver.RelayBidirectional(stream, buffered, upstream)
}

// CollectHeartbeat 汇总当前 Docker 节点架构、各应用总活跃副本数、总活跃连接数、逐实例状态清单与数据代理端点摘要。
func (d *Driver) CollectHeartbeat(_ context.Context) tunnel.HeartbeatPayload {
	d.mu.RLock()
	defer d.mu.RUnlock()
	replicas := make(map[int64]int, len(d.apps))
	activeConns := make(map[int64]int, len(d.apps))
	instances := make(map[int64][]tunnel.ReplicaRuntimeInfo, len(d.apps))
	dataEndpoints := make(map[int64]string, len(d.apps))
	active := 0
	for id, st := range d.apps {
		runCount := 0
		connSum := int64(0)
		list := make([]tunnel.ReplicaRuntimeInfo, 0, len(st.replicas))
		for _, r := range st.replicas {
			if r.running && !r.draining {
				runCount++
			}
			connSum += r.activeConns.Load()
			list = append(list, r.runtimeInfo())
		}
		replicas[id] = runCount
		activeConns[id] = int(connSum)
		instances[id] = list
		if sum := strings.TrimSpace(st.spec.DataEndpointsSummary); sum != "" {
			dataEndpoints[id] = sum
		}
		if runCount > 0 {
			active++
		}
	}
	return tunnel.HeartbeatPayload{
		Arch:             runtime.GOARCH,
		ActiveApps:       active,
		AppReplicas:      replicas,
		AppActiveConns:   activeConns,
		AppInstances:     instances,
		AppDataEndpoints: dataEndpoints,
	}
}

func (d *Driver) reapIdleContainers() {
	now := time.Now()
	type idleCandidate struct {
		appID      int64
		rep        *managedReplica
		removeHard bool // 超出 MinScale 的弹性扩容额外副本缩容时彻底删除释放端口；MinScale=0 最后一个保留冷备壳加速唤醒
	}
	var toReap []idleCandidate

	d.mu.RLock()
	for appID, st := range d.apps {
		idleSec := st.spec.IdleTimeoutSec
		if idleSec <= 0 {
			idleSec = 600
		}
		runningCount := 0
		for _, r := range st.replicas {
			if r.running && !r.draining {
				runningCount++
			}
		}
		for _, r := range st.replicas {
			if !r.running || r.draining || r.activeConns.Load() > 0 {
				continue
			}
			if runningCount <= st.spec.MinScale {
				break
			}
			if now.Sub(r.lastActiveAt) > time.Duration(idleSec)*time.Second {
				removeHard := runningCount > 1
				toReap = append(toReap, idleCandidate{appID: appID, rep: r, removeHard: removeHard})
				runningCount--
			}
		}
	}
	d.mu.RUnlock()

	for _, item := range toReap {
		stopCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_ = d.stopContainer(stopCtx, item.rep.containerName)
		if item.removeHard {
			_ = d.removeContainer(stopCtx, item.rep.containerName)
		}
		cancel()
		d.mu.Lock()
		item.rep.running = false
		if item.removeHard {
			if st := d.apps[item.appID]; st != nil {
				kept := make([]*managedReplica, 0, len(st.replicas))
				for _, cur := range st.replicas {
					if cur != item.rep {
						kept = append(kept, cur)
					}
				}
				st.replicas = kept
			}
		}
		d.mu.Unlock()
	}
}

func (d *Driver) idleReaperLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-d.stopCh:
			return
		case <-ticker.C:
			d.reapIdleContainers()
		}
	}
}

func (d *Driver) ensureNetwork(ctx context.Context) error {
	return d.ensureIsolatedNetwork(ctx)
}

func (d *Driver) createContainer(
	ctx context.Context,
	name, instanceID, image string,
	spec tunnel.ReleaseSpec,
	codeDir, depsDir string,
	hostPort int,
) error {
	containerPort := spec.ContainerPort
	if containerPort <= 0 {
		containerPort = 8080
	}
	return d.createContainerWithPorts(ctx, name, instanceID, image, spec, codeDir, depsDir, map[int]int{
		containerPort: hostPort,
	})
}

func (d *Driver) createContainerWithPorts(
	ctx context.Context,
	name, instanceID, image string,
	spec tunnel.ReleaseSpec,
	codeDir, depsDir string,
	portMap map[int]int,
) error {
	envs := make([]string, 0, len(spec.EnvVars)+5)
	for k, v := range spec.EnvVars {
		envs = append(envs, k+"="+v)
	}
	if spec.EntryPoint != "" {
		envs = append(envs, "FNDECK_ENTRY_POINT="+spec.EntryPoint)
	}
	// 自动注入节点与实例唯一身份，便于有状态房间服、分布式锁、指标标签与 /__drain 优雅迁移识别自身位置
	if d.nodeUID != "" {
		envs = append(envs, "FNDECK_NODE_UID="+d.nodeUID)
	}
	if instanceID != "" {
		envs = append(envs, "FNDECK_INSTANCE_ID="+instanceID)
	}

	binds := make([]string, 0, 3)
	if codeDir != "" {
		// Node.js 原生 ESM（import）会忽略 NODE_PATH，只沿代码目录向上查找 node_modules；
		// 在代码目录预先创建空挂载点，使只读叠加挂载 /app/code/node_modules:ro 在任何内核下均能无缝生效。
		if depsDir != "" && (spec.Runtime == consts.RuntimeNode || spec.Runtime == consts.RuntimeBun) {
			nmMount := filepath.Join(codeDir, "node_modules")
			if fi, statErr := os.Lstat(nmMount); statErr == nil && !fi.IsDir() {
				_ = os.Remove(nmMount)
			}
			_ = os.MkdirAll(nmMount, 0o755)
		}
		binds = append(binds, d.toHostPath(codeDir)+":/app/code:ro")
	}
	if depsDir != "" {
		if spec.Runtime == consts.RuntimeNode || spec.Runtime == consts.RuntimeBun {
			binds = append(binds, d.toHostPath(depsDir)+":/app/deps/node_modules:ro")
			if codeDir != "" {
				binds = append(binds, d.toHostPath(depsDir)+":/app/code/node_modules:ro")
			}
		} else {
			binds = append(binds, d.toHostPath(depsDir)+":/app/deps/site-packages:ro")
		}
	}

	exposedPorts := make(map[string]any, len(portMap))
	portBindings := make(map[string]any, len(portMap))
	containerPorts := make([]int, 0, len(portMap))
	for cPort := range portMap {
		containerPorts = append(containerPorts, cPort)
	}
	sort.Ints(containerPorts)
	for _, cPort := range containerPorts {
		hPort := portMap[cPort]
		if cPort < 1 || cPort > 65535 || hPort < 1 || hPort > 65535 {
			continue
		}
		portKey := fmt.Sprintf("%d/tcp", cPort)
		exposedPorts[portKey] = map[string]any{}
		portBindings[portKey] = []map[string]string{
			{"HostIp": "127.0.0.1", "HostPort": fmt.Sprintf("%d", hPort)},
		}
	}

	memBytes := int64(spec.MemoryMB) * 1024 * 1024
	if memBytes <= 0 {
		memBytes = 256 * 1024 * 1024
	}
	nanoCPUs := int64(spec.CPUCores * 1e9)
	if nanoCPUs <= 0 {
		nanoCPUs = 500_000_000
	}
	pidsLimit := calcContainerPidsLimit(spec.MemoryMB, spec.CPUCores)

	// 安全沙箱分级：
	// - 代码热加载模式（code）：强制只读根文件系统 + CapDrop ALL + 非 root UID 10001；
	// - 自定义 OCI 镜像模式（image，已受超管/镜像权限门禁保护）：开放可写容器根层并仅按需授予最小运行能力
	//   （允许 nginx/caddy/node 等标准镜像绑定 80 端口、写入 /var/cache 与 /var/run 及降权运行），
	//   同时保持 no-new-privileges、隔离网桥 + 防火墙、CPU/内存/PIDs/nofile 硬限制不弱化。
	hostConfig := map[string]any{
		"Binds":          binds,
		"NetworkMode":    defaultNetworkName,
		"ReadonlyRootfs": spec.Mode == consts.AppModeCode,
		"CapDrop":        []string{"ALL"},
		"SecurityOpt":    []string{"no-new-privileges:true"},
		"Tmpfs":          map[string]string{"/tmp": "rw,noexec,nosuid,size=64m,mode=1777"},
		"NanoCpus":       nanoCPUs,
		"Memory":         memBytes,
		"MemorySwap":     memBytes,
		"PidsLimit":      pidsLimit,
		// 显式放开容器文件句柄上限至 65535，避免高并发 WSS/TCP/UDP 长连接撞上宿主机默认 1024 限制
		"Ulimits": []map[string]any{
			{"Name": "nofile", "Soft": 65535, "Hard": 65535},
		},
		"PortBindings": portBindings,
	}
	if spec.Mode == consts.AppModeImage {
		hostConfig["CapAdd"] = []string{"CHOWN", "SETGID", "SETUID", "NET_BIND_SERVICE", "DAC_OVERRIDE"}
		// 自定义镜像可能需要在 /tmp 解压可执行脚本或临时二进制，保留 nosuid 与体积上限但移除 noexec
		hostConfig["Tmpfs"] = map[string]string{"/tmp": "rw,nosuid,size=128m,mode=1777"}
	}

	payload := map[string]any{
		"Image":        image,
		"Env":          envs,
		"ExposedPorts": exposedPorts,
		"Labels": map[string]string{
			"fndeck.managed":     "true",
			"fndeck.app_id":      fmt.Sprintf("%d", spec.AppID),
			"fndeck.workspace":   spec.WorkspaceSlug,
			"fndeck.app":         spec.AppSlug,
			"fndeck.instance_id": instanceID,
		},
		"HostConfig": hostConfig,
	}
	// 代码热加载模式强制以非 root 固定 UID/GID 运行，进一步收窄内核与容器逃逸面
	if spec.Mode == consts.AppModeCode {
		payload["User"] = fmt.Sprintf("%d:%d", runtimeNonRootUID, runtimeNonRootGID)
	}
	if len(spec.Command) > 0 {
		payload["Cmd"] = spec.Command
	}

	code, raw, err := d.dockerJSON(ctx, http.MethodPost, "/containers/create?name="+name, payload)
	if err != nil {
		return err
	}
	if code != http.StatusCreated && code != http.StatusOK {
		return gerror.Newf("创建 Docker 容器失败：%s", errfmt.ExtractDockerMessage(raw))
	}
	return nil
}

func (d *Driver) startContainer(ctx context.Context, name string) error {
	code, raw, err := d.dockerJSON(ctx, http.MethodPost, "/containers/"+name+"/start", nil)
	if err != nil {
		return err
	}
	if code != http.StatusNoContent && code != http.StatusNotModified && code != http.StatusOK {
		return gerror.Newf("启动 Docker 容器失败：%s", errfmt.ExtractDockerMessage(raw))
	}
	return nil
}

func (d *Driver) stopContainer(ctx context.Context, name string) error {
	_, _, err := d.dockerJSON(ctx, http.MethodPost, "/containers/"+name+"/stop?t=5", nil)
	return err
}

func (d *Driver) removeContainer(ctx context.Context, name string) error {
	_, _, err := d.dockerJSON(ctx, http.MethodDelete, "/containers/"+name+"?force=1", nil)
	return err
}

func dirSizeBytes(root string) (int64, error) {
	var total int64
	err := filepath.Walk(root, func(_ string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if info != nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total, err
}

func (d *Driver) dockerJSON(ctx context.Context, method, path string, body any) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, d.apiBase+path, reader)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return 0, nil, gerror.Wrap(err, "调用 Docker Engine API 失败")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, nil
}

// waitContainerReady 等待容器内进程真正开始处理 HTTP 请求。
// 不能使用裸 TCP Dial 兜底：Linux 下 docker-proxy 会在进程未 listen 前先接受 TCP 握手并随后 RST，
// 因此必须收到真实 HTTP 响应（如 /__health 返回 <500，自定义镜像兜底探测 / 收到任意有效 HTTP 响应）才视为就绪；
// 若容器在等待期间提前异常退出，立即中止轮询并附带退出码与尾部日志，便于快速定位启动故障。
func (d *Driver) waitContainerReady(ctx context.Context, containerName string, port int, mode string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	startedAt := time.Now()
	client := &http.Client{
		Timeout: 800 * time.Millisecond,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	probeURLs := []string{fmt.Sprintf("http://127.0.0.1:%d/__health", port)}
	if mode == consts.AppModeImage {
		probeURLs = append(probeURLs, fmt.Sprintf("http://127.0.0.1:%d/", port))
	}
	var lastCheck time.Time
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		for _, u := range probeURLs {
			if resp, err := client.Get(u); err == nil {
				_ = resp.Body.Close()
				if resp.StatusCode < 500 || (mode == consts.AppModeImage && strings.HasSuffix(u, "/")) {
					return nil
				}
			}
		}
		// 容器启动 300ms 后每隔 450ms 核查运行状态，若进程已崩溃退出立即返回退出码与日志，不必干等超时
		if containerName != "" && d != nil && d.httpClient != nil && time.Since(startedAt) >= 300*time.Millisecond && time.Since(lastCheck) >= 450*time.Millisecond {
			lastCheck = time.Now()
			if exited, exitCode, oomKilled := d.inspectContainerExited(ctx, containerName); exited {
				tail := d.readContainerLogTail(ctx, containerName, 15)
				reason := fmt.Sprintf("应用容器启动后异常退出（exit_code=%d", exitCode)
				if oomKilled {
					reason += ", OOMKilled"
				}
				reason += "）"
				if summary := firstMeaningfulLine(tail); summary != "" {
					return gerror.Newf("%s：%s", reason, summary)
				}
				return gerror.New(reason)
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	if containerName != "" && d != nil && d.httpClient != nil {
		if tail := d.readContainerLogTail(ctx, containerName, 10); tail != "" {
			if summary := firstMeaningfulLine(tail); summary != "" {
				return gerror.Newf("等待应用容器健康就绪超时（最近日志：%s）", summary)
			}
		}
	}
	return gerror.New("等待应用容器健康就绪超时")
}

// inspectContainerExited 查询容器当前是否已处于退出/崩溃状态。
func (d *Driver) inspectContainerExited(ctx context.Context, name string) (exited bool, exitCode int, oomKilled bool) {
	code, raw, err := d.dockerJSON(ctx, http.MethodGet, "/containers/"+name+"/json", nil)
	if err != nil || code != http.StatusOK {
		return false, 0, false
	}
	var info struct {
		State struct {
			Running   bool   `json:"Running"`
			Status    string `json:"Status"`
			ExitCode  int    `json:"ExitCode"`
			OOMKilled bool   `json:"OOMKilled"`
		} `json:"State"`
	}
	if json.Unmarshal(raw, &info) != nil {
		return false, 0, false
	}
	if !info.State.Running && (info.State.Status == "exited" || info.State.Status == "dead") {
		return true, info.State.ExitCode, info.State.OOMKilled
	}
	return false, 0, false
}

// readContainerLogTail 拉取指定容器最近 N 行 stdout/stderr 日志（用于装包或启动崩溃诊断）。
func (d *Driver) readContainerLogTail(ctx context.Context, name string, lines int) string {
	if d == nil || d.httpClient == nil || name == "" {
		return ""
	}
	logCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	endpoint := fmt.Sprintf("%s/containers/%s/logs?stdout=1&stderr=1&tail=%d", d.apiBase, name, lines)
	req, err := http.NewRequestWithContext(logCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ""
	}
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	return strings.TrimSpace(stripDockerLogFrames(raw))
}

func firstMeaningfulLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	for _, ln := range lines {
		s := strings.TrimSpace(ln)
		if s == "" {
			continue
		}
		if strings.Contains(s, "Error") || strings.Contains(s, "error") || strings.Contains(s, "ERR") || strings.Contains(s, "failed") || strings.Contains(s, "失败") {
			if len(s) > 220 {
				return s[:220] + "..."
			}
			return s
		}
	}
	for i := len(lines) - 1; i >= 0; i-- {
		s := strings.TrimSpace(lines[i])
		if s != "" {
			if len(s) > 220 {
				return s[:220] + "..."
			}
			return s
		}
	}
	return ""
}

// cleanupOrphanAppContainers 清理宿主机上属于指定应用但已不在当前内存副本表中的历史孤儿容器（如 Agent 重启前遗留的旧副本）。
func (d *Driver) cleanupOrphanAppContainers(ctx context.Context, appID int64) {
	if d == nil || d.httpClient == nil || appID <= 0 {
		return
	}
	keep := make(map[string]struct{})
	d.mu.RLock()
	if st := d.apps[appID]; st != nil {
		for _, r := range st.replicas {
			keep[r.containerName] = struct{}{}
		}
	}
	d.mu.RUnlock()

	code, raw, err := d.dockerJSON(ctx, http.MethodGet, "/containers/json?all=1", nil)
	if err != nil || code != http.StatusOK {
		return
	}
	var list []struct {
		ID     string            `json:"Id"`
		Names  []string          `json:"Names"`
		Labels map[string]string `json:"Labels"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return
	}
	wantApp := strconv.FormatInt(appID, 10)
	for _, c := range list {
		if c.Labels["fndeck.managed"] != "true" || c.Labels["fndeck.app_id"] != wantApp {
			continue
		}
		isTracked := false
		for _, n := range c.Names {
			clean := strings.TrimPrefix(n, "/")
			if _, ok := keep[clean]; ok {
				isTracked = true
				break
			}
		}
		if !isTracked {
			_ = d.removeContainer(ctx, c.ID)
		}
	}
}

func pickFreeLocalPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, gerror.Wrap(err, "分配本地空闲端口失败")
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// allocateLocalPorts 为容器主端口及所有去重附加端口一次性分配互不冲突的 127.0.0.1 空闲端口。
// 分配期间保持所有临时监听句柄打开，避免内核在同一次分配循环内将刚关闭的端口立刻复用给下一个容器端口。
func allocateLocalPorts(primaryContainerPort int, routes []tunnel.PortRoute) (int, map[int]int, error) {
	containerPorts := tunnel.CollectUniqueContainerPorts(primaryContainerPort, routes)
	listeners := make([]net.Listener, 0, len(containerPorts))
	defer func() {
		for _, ln := range listeners {
			_ = ln.Close()
		}
	}()
	portMap := make(map[int]int, len(containerPorts))
	primaryHostPort := 0
	for i, cPort := range containerPorts {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, nil, gerror.Wrapf(err, "为容器端口 %d 分配本地空闲端口失败", cPort)
		}
		listeners = append(listeners, ln)
		hPort := ln.Addr().(*net.TCPAddr).Port
		portMap[cPort] = hPort
		if i == 0 {
			primaryHostPort = hPort
		}
	}
	return primaryHostPort, portMap, nil
}

// stripDockerLogFrames 解析 Docker 多路复用日志流的 8 字节头部（兼容 TTY 非帧模式）。
func stripDockerLogFrames(raw []byte) string {
	if len(raw) < 8 || (raw[0] != 1 && raw[0] != 2) || raw[1] != 0 || raw[2] != 0 || raw[3] != 0 {
		return string(raw)
	}
	var out bytes.Buffer
	for len(raw) >= 8 {
		frameLen := int(binary.BigEndian.Uint32(raw[4:8]))
		raw = raw[8:]
		if frameLen > len(raw) {
			frameLen = len(raw)
		}
		out.Write(raw[:frameLen])
		raw = raw[frameLen:]
	}
	return out.String()
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
