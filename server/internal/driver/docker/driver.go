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
	"sync/atomic"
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
	spec          tunnel.ReleaseSpec
	containerName string
	hostPort      int
	running       bool
	lastActiveAt  time.Time
	activeConns   int64 // 当前在途代理连接数（含长连接 WebSocket/SSE），大于 0 时禁止空闲回收休眠
}

// Driver 为纯 Docker 节点驱动实现。
type Driver struct {
	socketPath  string
	workDir     string
	hostWorkDir string // 供宿主机 Docker 挂载给函数容器的真实源路径（自动适配命名储存卷与宿主机绑定目录）
	hubWSURL    string // Agent 自身连接 Hub 的 WebSocket 地址，用于推导同链路最优直连 HTTP 下载地址
	httpClient  *http.Client
	apiBase     string

	mu        sync.RWMutex
	apps      map[int64]*managedApp
	wakeGroup singleflight.Group
	stopCh    chan struct{}
}

// Config 定义 Docker 驱动初始化参数。
type Config struct {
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
	}
	// 创建容器或构建依赖层前确保目标运行时/自定义镜像已在本地就绪（缺失时自动拉取）
	pulled, err := d.ensureImage(ctx, imageRef)
	if err != nil {
		return nil, err
	}
	if pulled {
		buildLogs.WriteString("已自动拉取镜像：" + imageRef + "\n")
	}

	if spec.Mode == consts.AppModeCode {
		codeDir = filepath.Join(d.workDir, "apps", fmt.Sprintf("app-%d-v%d", spec.AppID, spec.VersionNo))
		// 优先基于 Agent 自身已连通的 HubWSURL 推导直连 HTTP 下载地址（如 P2P 内网 IP 或本机回环），
		// 走独立 HTTP 连接流式拉取与校验，既绕开慢速 FRP 公网转发，也不占用 WS 控制隧道带宽。
		downloadURL := driver.ResolveArtifactDownloadURL(d.hubWSURL, spec.ArtifactURL)
		if err := driver.DownloadAndExtractBundle(ctx, downloadURL, spec.ArtifactSHA256, codeDir); err != nil {
			return nil, err
		}
		buildLogs.WriteString("代码包下载并校验解压完成\n")

		depsHash := strings.TrimSpace(spec.DepsHash)
		if depsHash != "" {
			depsDir = filepath.Join(d.workDir, "deps-cache", fmt.Sprintf("%s-%s", spec.Runtime, depsHash[:min(16, len(depsHash))]))
			marker := filepath.Join(depsDir, ".ready")
			if _, statErr := os.Stat(marker); statErr == nil {
				depsCacheHit = true
				buildLogs.WriteString("命中本地依赖缓存：" + filepath.Base(depsDir) + "\n")
			} else {
				installLog, installErr := d.buildDepsLayer(ctx, imageRef, spec.Runtime, codeDir, depsDir)
				buildLogs.WriteString(installLog)
				if installErr != nil {
					_ = os.RemoveAll(depsDir)
					return nil, gerror.Wrap(installErr, "依赖安装失败（如含 C/C++ 编译或系统库需求，请改用自定义镜像轨道）")
				}
				_ = os.WriteFile(marker, []byte(time.Now().Format(time.RFC3339)), 0o644)
			}
		}
	}

	containerName := fmt.Sprintf("fndeck-app-%d", spec.AppID)
	_ = d.removeContainer(ctx, containerName)

	hostPort, err := pickFreeLocalPort()
	if err != nil {
		return nil, err
	}
	d.syncEgressForSpec(ctx, spec)
	if err = d.createContainer(ctx, containerName, imageRef, spec, codeDir, depsDir, hostPort); err != nil {
		return nil, err
	}

	state := &managedApp{
		spec:          spec,
		containerName: containerName,
		hostPort:      hostPort,
		running:       false,
		lastActiveAt:  time.Now(),
	}
	d.mu.Lock()
	d.apps[spec.AppID] = state
	d.mu.Unlock()

	status := consts.AppStatusSleeping
	replicas := 0
	if spec.MinScale >= 1 {
		if _, wakeErr := d.ensureRunning(ctx, spec.AppID); wakeErr != nil {
			return nil, wakeErr
		}
		status = consts.AppStatusRunning
		replicas = 1
	}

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

// HandleDeleteApp 停止并删除容器及本地代码目录。
func (d *Driver) HandleDeleteApp(ctx context.Context, req tunnel.DeleteAppRequest) error {
	d.mu.Lock()
	delete(d.apps, req.AppID)
	d.mu.Unlock()
	err := d.removeContainer(ctx, fmt.Sprintf("fndeck-app-%d", req.AppID))
	removeAllAppCodeDirs(filepath.Join(d.workDir, "apps"), req.AppID)
	return err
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

// HandleGetLogs 从 Docker Engine 拉取最近 N 行容器标准输出与错误日志。
func (d *Driver) HandleGetLogs(ctx context.Context, req tunnel.GetLogsRequest) (*tunnel.GetLogsResult, error) {
	lines := req.Lines
	if lines <= 0 {
		lines = 100
	}
	name := fmt.Sprintf("fndeck-app-%d", req.AppID)
	endpoint := fmt.Sprintf("%s/containers/%s/logs?stdout=1&stderr=1&tail=%d", d.apiBase, name, lines)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := d.httpClient.Do(httpReq)
	if err != nil {
		return nil, gerror.Wrap(err, "拉取 Docker 容器日志失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return &tunnel.GetLogsResult{Lines: []string{}}, nil
	}
	raw, _ := io.ReadAll(resp.Body)
	decoded := stripDockerLogFrames(raw)
	if strings.TrimSpace(decoded) == "" {
		return &tunnel.GetLogsResult{Lines: []string{}}, nil
	}
	return &tunnel.GetLogsResult{
		Lines: strings.Split(strings.TrimRight(decoded, "\n"), "\n"),
	}, nil
}

// HandleProxyStream 承接 Hub 隧道转发的业务请求：若容器休眠则经 singleflight 唤醒后透传流量，
// 并在长连接（WebSocket / SSE）存活期间维护活跃连接计数，防止空闲回收误杀在线连接。
func (d *Driver) HandleProxyStream(ctx context.Context, hdr tunnel.ProxyHeader, stream net.Conn, buffered io.Reader) error {
	port, err := d.ensureRunning(ctx, hdr.AppID)
	if err != nil {
		return err
	}
	d.mu.RLock()
	st := d.apps[hdr.AppID]
	d.mu.RUnlock()
	if st != nil {
		atomic.AddInt64(&st.activeConns, 1)
		defer func() {
			atomic.AddInt64(&st.activeConns, -1)
			d.mu.Lock()
			st.lastActiveAt = time.Now()
			d.mu.Unlock()
		}()
	}
	upstream, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 5*time.Second)
	if err != nil {
		return gerror.Wrap(err, "连接本地应用容器端口失败")
	}
	return driver.RelayBidirectional(stream, buffered, upstream)
}

// CollectHeartbeat 汇总当前 Docker 节点架构与各托管应用活跃副本数。
func (d *Driver) CollectHeartbeat(_ context.Context) tunnel.HeartbeatPayload {
	d.mu.RLock()
	defer d.mu.RUnlock()
	replicas := make(map[int64]int, len(d.apps))
	active := 0
	for id, st := range d.apps {
		if st.running {
			replicas[id] = 1
			active++
		} else {
			replicas[id] = 0
		}
	}
	return tunnel.HeartbeatPayload{
		Arch:        runtime.GOARCH,
		ActiveApps:  active,
		AppReplicas: replicas,
	}
}

// ensureRunning 使用 singleflight 合并并发冷启动唤醒请求，保证 0→1 仅启动一次且不丢首包。
func (d *Driver) ensureRunning(ctx context.Context, appID int64) (int, error) {
	d.mu.Lock()
	st, ok := d.apps[appID]
	if ok && st.running {
		st.lastActiveAt = time.Now()
		port := st.hostPort
		d.mu.Unlock()
		return port, nil
	}
	d.mu.Unlock()
	if !ok {
		return 0, gerror.Newf("本地节点未托管应用 ID=%d", appID)
	}

	key := fmt.Sprintf("wake-%d", appID)
	v, err, _ := d.wakeGroup.Do(key, func() (any, error) {
		d.mu.RLock()
		cur := d.apps[appID]
		d.mu.RUnlock()
		if cur == nil {
			return 0, gerror.New("应用已被移除")
		}
		if cur.running {
			return cur.hostPort, nil
		}
		if startErr := d.startContainer(ctx, cur.containerName); startErr != nil {
			return 0, startErr
		}
		if waitErr := waitContainerReady(ctx, cur.hostPort, 15*time.Second); waitErr != nil {
			return 0, waitErr
		}
		d.mu.Lock()
		cur.running = true
		cur.lastActiveAt = time.Now()
		d.mu.Unlock()
		return cur.hostPort, nil
	})
	if err != nil {
		return 0, err
	}
	return v.(int), nil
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

func (d *Driver) reapIdleContainers() {
	now := time.Now()
	var toStop []*managedApp

	d.mu.RLock()
	for _, st := range d.apps {
		if !st.running || st.spec.MinScale >= 1 || atomic.LoadInt64(&st.activeConns) > 0 {
			continue
		}
		idleSec := st.spec.IdleTimeoutSec
		if idleSec <= 0 {
			idleSec = 600
		}
		if now.Sub(st.lastActiveAt) > time.Duration(idleSec)*time.Second {
			toStop = append(toStop, st)
		}
	}
	d.mu.RUnlock()

	for _, st := range toStop {
		stopCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_ = d.stopContainer(stopCtx, st.containerName)
		cancel()
		d.mu.Lock()
		st.running = false
		d.mu.Unlock()
	}
}

func (d *Driver) ensureNetwork(ctx context.Context) error {
	return d.ensureIsolatedNetwork(ctx)
}

func (d *Driver) createContainer(ctx context.Context, name, image string, spec tunnel.ReleaseSpec, codeDir, depsDir string, hostPort int) error {
	envs := make([]string, 0, len(spec.EnvVars)+3)
	for k, v := range spec.EnvVars {
		envs = append(envs, k+"="+v)
	}
	if spec.EntryPoint != "" {
		envs = append(envs, "FNDECK_ENTRY_POINT="+spec.EntryPoint)
	}

	binds := make([]string, 0, 2)
	if codeDir != "" {
		binds = append(binds, d.toHostPath(codeDir)+":/app/code:ro")
	}
	if depsDir != "" {
		if spec.Runtime == consts.RuntimeNode || spec.Runtime == consts.RuntimeBun {
			binds = append(binds, d.toHostPath(depsDir)+":/app/deps/node_modules:ro")
		} else {
			binds = append(binds, d.toHostPath(depsDir)+":/app/deps/site-packages:ro")
		}
	}

	containerPort := spec.ContainerPort
	if containerPort <= 0 {
		containerPort = 8080
	}
	portKey := fmt.Sprintf("%d/tcp", containerPort)
	memBytes := int64(spec.MemoryMB) * 1024 * 1024
	if memBytes <= 0 {
		memBytes = 256 * 1024 * 1024
	}
	nanoCPUs := int64(spec.CPUCores * 1e9)
	if nanoCPUs <= 0 {
		nanoCPUs = 500_000_000
	}
	pidsLimit := int64(128)

	payload := map[string]any{
		"Image": image,
		"Env":   envs,
		"ExposedPorts": map[string]any{
			portKey: map[string]any{},
		},
		"Labels": map[string]string{
			"fndeck.managed":   "true",
			"fndeck.app_id":    fmt.Sprintf("%d", spec.AppID),
			"fndeck.workspace": spec.WorkspaceSlug,
			"fndeck.app":       spec.AppSlug,
		},
		"HostConfig": map[string]any{
			"Binds":          binds,
			"NetworkMode":    defaultNetworkName,
			"ReadonlyRootfs": true,
			"CapDrop":        []string{"ALL"},
			"SecurityOpt":    []string{"no-new-privileges:true"},
			"Tmpfs":          map[string]string{"/tmp": "rw,noexec,nosuid,size=64m,mode=1777"},
			"NanoCpus":       nanoCPUs,
			"Memory":         memBytes,
			"MemorySwap":     memBytes,
			"PidsLimit":      pidsLimit,
			"PortBindings": map[string]any{
				portKey: []map[string]string{
					{"HostIp": "127.0.0.1", "HostPort": fmt.Sprintf("%d", hostPort)},
				},
			},
		},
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

// buildDepsLayer 启动强受限临时装包容器将依赖安装到节点本地共享缓存目录：
// 1. 禁用 npm/bun 第三方包生命周期安装脚本（--ignore-scripts），防供应链/恶意 package.json 执行任意代码；
// 2. 强制非 root UID、只读根文件系统、PidsLimit、no-new-privileges、隔离网桥与 256MB 产物磁盘上限。
func (d *Driver) buildDepsLayer(ctx context.Context, image, rt, codeDir, depsDir string) (string, error) {
	if err := os.MkdirAll(depsDir, 0o755); err != nil {
		return "", err
	}
	_ = os.Chown(depsDir, runtimeNonRootUID, runtimeNonRootGID)
	_ = os.Chmod(depsDir, 0o777)

	var cmd []string
	switch rt {
	case consts.RuntimeNode:
		cmd = []string{"sh", "-c", "cp /src/package.json /tmp/package.json && cd /tmp && npm install --omit=dev --no-audit --no-fund --ignore-scripts && if [ -d /tmp/node_modules ]; then cp -r /tmp/node_modules/* /deps/; fi"}
	case consts.RuntimeBun:
		cmd = []string{"sh", "-c", "cp /src/package.json /tmp/package.json && cd /tmp && bun install --production --no-save --ignore-scripts && if [ -d /tmp/node_modules ]; then cp -r /tmp/node_modules/* /deps/; fi"}
	default:
		cmd = []string{"sh", "-c", "pip install --no-cache-dir --target /deps -r /src/requirements.txt"}
	}
	builderName := fmt.Sprintf("fndeck-deps-%d", time.Now().UnixNano())
	payload := map[string]any{
		"Image": image,
		"User":  fmt.Sprintf("%d:%d", runtimeNonRootUID, runtimeNonRootGID),
		"Env": []string{
			"HOME=/tmp",
			"npm_config_cache=/tmp/.npm",
			"BUN_INSTALL_CACHE_DIR=/tmp/.bun",
			"PIP_CACHE_DIR=/tmp/.pip",
		},
		"Cmd": cmd,
		"HostConfig": map[string]any{
			"Binds":          []string{d.toHostPath(codeDir) + ":/src:ro", d.toHostPath(depsDir) + ":/deps:rw"},
			"NetworkMode":    defaultNetworkName,
			"ReadonlyRootfs": true,
			"Tmpfs":          map[string]string{"/tmp": "rw,nosuid,size=256m,mode=1777"},
			"Memory":         int64(512 * 1024 * 1024),
			"MemorySwap":     int64(512 * 1024 * 1024),
			"NanoCpus":       int64(1e9),
			"PidsLimit":      int64(64),
			"CapDrop":        []string{"ALL"},
			"SecurityOpt":    []string{"no-new-privileges:true"},
		},
	}
	code, raw, err := d.dockerJSON(ctx, http.MethodPost, "/containers/create?name="+builderName, payload)
	if err != nil || (code != http.StatusCreated && code != http.StatusOK) {
		return string(raw), gerror.Newf("创建依赖安装容器失败: %v %s", err, string(raw))
	}
	defer func() { _ = d.removeContainer(context.Background(), builderName) }()

	if err = d.startContainer(ctx, builderName); err != nil {
		return "", err
	}
	waitCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	_, waitRaw, waitErr := d.dockerJSON(waitCtx, http.MethodPost, "/containers/"+builderName+"/wait", nil)
	if waitErr != nil {
		return "", gerror.Wrap(waitErr, "依赖安装超时或失败")
	}
	var waitResp struct {
		StatusCode int `json:"StatusCode"`
	}
	_ = json.Unmarshal(waitRaw, &waitResp)
	if waitResp.StatusCode != 0 {
		return fmt.Sprintf("依赖安装容器退出码=%d\n", waitResp.StatusCode), gerror.Newf("依赖安装退出码非零：%d", waitResp.StatusCode)
	}
	_ = os.Chmod(depsDir, 0o755)
	if totalSize, sizeErr := dirSizeBytes(depsDir); sizeErr == nil && totalSize > maxDepsDirBytes {
		return "", gerror.Newf("依赖安装产物超过单层上限（最大 %d MB）", maxDepsDirBytes/(1024*1024))
	}
	return "依赖安装完成并已写入节点缓存\n", nil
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
// 因此必须收到真实 HTTP 响应（如 /__health 返回 200，或自定义镜像返回任意有效 HTTP 响应）才视为就绪。
func waitContainerReady(ctx context.Context, port int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 800 * time.Millisecond}
	healthURL := fmt.Sprintf("http://127.0.0.1:%d/__health", port)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if resp, err := client.Get(healthURL); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode < 500 {
				return nil
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	return gerror.New("等待应用容器健康就绪超时")
}

func pickFreeLocalPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, gerror.Wrap(err, "分配本地空闲端口失败")
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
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
