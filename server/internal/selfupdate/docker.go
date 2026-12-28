package selfupdate

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/service/errfmt"
)

const (
	envUpdateOldContainer = "FNDECK_UPDATE_OLD_CONTAINER"
	envUpdateTargetImage  = "FNDECK_UPDATE_TARGET_IMAGE"
	envUpdateDrainSec     = "FNDECK_UPDATE_DRAIN_SEC"
	envDockerSock         = "FNDECK_DOCKER_SOCK"
)

type dockerClient struct {
	httpClient *http.Client
	apiBase    string
	socketPath string
}

func newDockerClient(socketPath string) *dockerClient {
	sock := strings.TrimSpace(socketPath)
	if sock == "" {
		sock = "/var/run/docker.sock"
	}
	var (
		transport *http.Transport
		apiBase   string
	)
	if strings.HasPrefix(sock, "http://") || strings.HasPrefix(sock, "https://") {
		apiBase = strings.TrimRight(sock, "/")
		transport = &http.Transport{MaxIdleConns: 8}
	} else {
		apiBase = "http://docker"
		transport = &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sock)
			},
		}
	}
	return &dockerClient{
		httpClient: &http.Client{Transport: transport, Timeout: 30 * time.Second},
		apiBase:    apiBase,
		socketPath: sock,
	}
}

func (c *dockerClient) doJSON(ctx context.Context, method, path string, body any) (int, []byte, error) {
	var reqBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reqBody = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.apiBase+path, reqBody)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	return resp.StatusCode, raw, err
}

func (c *dockerClient) pullImage(ctx context.Context, imageRef string) error {
	ref := NormalizeImageRef(imageRef)
	if ref == "" {
		return gerror.New("目标容器镜像地址不能为空")
	}
	pullCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	pullHTTP := &http.Client{
		Transport: c.httpClient.Transport,
		Timeout:   180 * time.Second,
	}
	req, err := http.NewRequestWithContext(pullCtx, http.MethodPost, c.apiBase+"/images/create?fromImage="+url.QueryEscape(ref), nil)
	if err != nil {
		return err
	}
	resp, err := pullHTTP.Do(req)
	if err != nil {
		return gerror.Wrapf(err, "拉取镜像 %s 失败", ref)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
		return gerror.Newf("拉取镜像 %s 失败：%s", ref, errfmt.ExtractDockerMessage(raw))
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var firstErr string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var evt struct {
			Error       string `json:"error"`
			ErrorDetail struct {
				Message string `json:"message"`
			} `json:"errorDetail"`
		}
		if json.Unmarshal([]byte(line), &evt) == nil {
			if msg := strings.TrimSpace(evt.Error); msg != "" && firstErr == "" {
				firstErr = msg
			} else if msg := strings.TrimSpace(evt.ErrorDetail.Message); msg != "" && firstErr == "" {
				firstErr = msg
			}
		}
	}
	if firstErr != "" {
		return gerror.Newf("拉取镜像 %s 失败：%s", ref, errfmt.FriendlyText(firstErr))
	}
	return scanner.Err()
}

func (c *dockerClient) inspectImageID(ctx context.Context, imageRef string) (string, error) {
	code, raw, err := c.doJSON(ctx, http.MethodGet, "/images/"+url.PathEscape(NormalizeImageRef(imageRef))+"/json", nil)
	if err != nil {
		return "", err
	}
	if code != http.StatusOK {
		return "", gerror.Newf("校验本地镜像 %s 失败（HTTP %d）", imageRef, code)
	}
	var img struct {
		ID string `json:"Id"`
	}
	if err = json.Unmarshal(raw, &img); err != nil {
		return "", err
	}
	return strings.TrimSpace(img.ID), nil
}

// dockerInspectContainer 仅保留容器重建所需的标准 Docker Engine 字段。
type dockerInspectContainer struct {
	ID      string `json:"Id"`
	Name    string `json:"Name"`
	Image   string `json:"Image"`
	State   struct {
		Running    bool   `json:"Running"`
		Restarting bool   `json:"Restarting"`
		Status     string `json:"Status"`
		ExitCode   int    `json:"ExitCode"`
		Error      string `json:"Error"`
	} `json:"State"`
	Config          map[string]any `json:"Config"`
	HostConfig      map[string]any `json:"HostConfig"`
	NetworkSettings struct {
		Networks map[string]map[string]any `json:"Networks"`
	} `json:"NetworkSettings"`
}

func (c *dockerClient) inspectContainer(ctx context.Context, idOrName string) (*dockerInspectContainer, error) {
	code, raw, err := c.doJSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(idOrName)+"/json", nil)
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		return nil, gerror.Newf("读取容器 %s 详情失败（HTTP %d）: %s", idOrName, code, errfmt.ExtractDockerMessage(raw))
	}
	var info dockerInspectContainer
	if err = json.Unmarshal(raw, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

func detectDockerCapability(ctx context.Context, opts Options) (Capability, bool) {
	sock := strings.TrimSpace(opts.DockerSocket)
	if sock == "" {
		sock = "/var/run/docker.sock"
	}
	if !strings.HasPrefix(sock, "http://") && !strings.HasPrefix(sock, "https://") {
		if _, err := os.Stat(sock); err != nil {
			return Capability{}, false
		}
	}
	cli := newDockerClient(sock)
	pCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	code, _, err := cli.doJSON(pCtx, http.MethodGet, "/_ping", nil)
	if err != nil || code != http.StatusOK {
		return Capability{}, false
	}

	selfID := findSelfContainerID(pCtx, cli, opts)
	if selfID == "" {
		return Capability{}, false
	}
	info, err := cli.inspectContainer(pCtx, selfID)
	if err != nil {
		return Capability{}, false
	}
	runningImage := ""
	if info.Config != nil {
		if img, ok := info.Config["Image"].(string); ok {
			runningImage = strings.TrimSpace(img)
		}
	}
	return Capability{
		Capable:      true,
		Method:       MethodDocker,
		RunningImage: runningImage,
		ContainerID:  info.ID,
	}, true
}

func findSelfContainerID(ctx context.Context, cli *dockerClient, opts Options) string {
	// 1. 优先从 Linux /proc/self/mountinfo 或 /proc/self/cgroup 解析当前 64 位容器 ID（兼容 host 网络）
	if id := detectSelfContainerIDFromProc(); id != "" {
		if _, err := cli.inspectContainer(ctx, id); err == nil {
			return id
		}
	}
	// 2. 尝试 HOSTNAME（非 host 网络模式下容器 hostname 默认为 12 位短容器 ID）
	if host, err := os.Hostname(); err == nil {
		host = strings.TrimSpace(host)
		if len(host) >= 12 && isHexString(host) {
			if info, iErr := cli.inspectContainer(ctx, host); iErr == nil && info.ID != "" {
				return info.ID
			}
		}
	}
	// 3. 兜底扫描运行中容器，按 UID 环境变量精准匹配自身容器
	code, raw, err := cli.doJSON(ctx, http.MethodGet, "/containers/json", nil)
	if err != nil || code != http.StatusOK {
		return ""
	}
	var list []struct {
		ID    string   `json:"Id"`
		Image string   `json:"Image"`
		Names []string `json:"Names"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return ""
	}
	keyword := "fndeck-" + strings.TrimSpace(opts.Component)
	envKey := "FNDECK_NODE_UID="
	if opts.Component == "gateway" {
		envKey = "FNDECK_GATEWAY_UID="
	}
	wantEnv := ""
	if uid := strings.TrimSpace(opts.UID); uid != "" {
		wantEnv = envKey + uid
	}
	for _, item := range list {
		matched := strings.Contains(strings.ToLower(item.Image), keyword)
		for _, n := range item.Names {
			if strings.Contains(strings.ToLower(n), keyword) {
				matched = true
			}
		}
		if !matched {
			continue
		}
		if wantEnv == "" {
			return item.ID
		}
		info, iErr := cli.inspectContainer(ctx, item.ID)
		if iErr != nil || info.Config == nil {
			continue
		}
		if envAny, ok := info.Config["Env"].([]any); ok {
			for _, e := range envAny {
				if s, ok := e.(string); ok && s == wantEnv {
					return info.ID
				}
			}
		}
	}
	return ""
}

func detectSelfContainerIDFromProc() string {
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
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')) {
			return false
		}
	}
	return true
}

func triggerDockerSelfUpdate(ctx context.Context, opts Options, capInfo Capability, req Request) (*Result, error) {
	cli := newDockerClient(opts.DockerSocket)
	selfInfo, err := cli.inspectContainer(ctx, capInfo.ContainerID)
	if err != nil {
		return nil, err
	}
	oldImage := capInfo.RunningImage
	if oldImage == "" && selfInfo.Config != nil {
		if s, ok := selfInfo.Config["Image"].(string); ok {
			oldImage = strings.TrimSpace(s)
		}
	}
	oldImageID := strings.TrimSpace(selfInfo.Image)
	targetImage := ResolveTargetImage(oldImage, req.TargetImage, req.TargetVersion, opts.DefaultImage)

	// 1. 拉取目标最新镜像（拉取失败直接中止，原进程零影响）
	if err = cli.pullImage(ctx, targetImage); err != nil {
		return nil, err
	}
	newImageID, err := cli.inspectImageID(ctx, targetImage)
	if err != nil {
		return nil, err
	}

	// 2. 若镜像 Digest 未变化且未要求强制重启，直接返回已是最新
	if !req.ForceRestart && oldImageID != "" && newImageID == oldImageID {
		return &Result{
			Status:      StatusUpToDate,
			Method:      MethodDocker,
			Message:     "当前运行的容器镜像已是仓库最新版本，无需重启",
			OldImage:    oldImage,
			TargetImage: targetImage,
			OldImageID:  oldImageID,
			NewImageID:  newImageID,
		}, nil
	}

	// 3. 启动短命 Helper 容器执行原容器停机、重建与失败自动回滚
	binaryPath := strings.TrimSpace(opts.BinaryPath)
	if binaryPath == "" {
		binaryPath = "/app/fndeck-" + strings.TrimSpace(opts.Component)
	}
	helperName := fmt.Sprintf("fndeck-%s-updater-%d", strings.TrimSpace(opts.Component), time.Now().Unix())
	hostCfg := map[string]any{
		"AutoRemove": true,
	}
	sock := strings.TrimSpace(opts.DockerSocket)
	if strings.HasPrefix(sock, "http://") || strings.HasPrefix(sock, "https://") {
		hostCfg["NetworkMode"] = "host"
	} else {
		hostCfg["NetworkMode"] = "none"
		hostCfg["Binds"] = []string{sock + ":" + sock}
	}
	helperBody := map[string]any{
		"Image":      targetImage,
		"Entrypoint": []string{binaryPath, "-self-update-helper"},
		"Env": []string{
			envDockerSock + "=" + sock,
			envUpdateOldContainer + "=" + selfInfo.ID,
			envUpdateTargetImage + "=" + targetImage,
			envUpdateDrainSec + "=2",
		},
		"Labels": map[string]string{
			"fndeck.role":      "self-update-helper",
			"fndeck.component": strings.TrimSpace(opts.Component),
		},
		"HostConfig": hostCfg,
	}

	createCode, createRaw, err := cli.doJSON(ctx, http.MethodPost, "/containers/create?name="+url.QueryEscape(helperName), helperBody)
	if err != nil {
		return nil, gerror.Wrap(err, "创建自更新辅助容器失败")
	}
	if createCode != http.StatusCreated && createCode != http.StatusOK {
		return nil, gerror.Newf("创建自更新辅助容器失败（HTTP %d）: %s", createCode, errfmt.ExtractDockerMessage(createRaw))
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err = json.Unmarshal(createRaw, &created); err != nil || strings.TrimSpace(created.ID) == "" {
		return nil, gerror.New("解析自更新辅助容器 ID 失败")
	}

	startCode, startRaw, err := cli.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(created.ID)+"/start", nil)
	if err != nil {
		_, _, _ = cli.doJSON(context.Background(), http.MethodDelete, "/containers/"+url.PathEscape(created.ID)+"?force=true", nil)
		return nil, gerror.Wrap(err, "启动自更新辅助容器失败")
	}
	if startCode != http.StatusNoContent && startCode != http.StatusNotModified && startCode != http.StatusOK {
		_, _, _ = cli.doJSON(context.Background(), http.MethodDelete, "/containers/"+url.PathEscape(created.ID)+"?force=true", nil)
		return nil, gerror.Newf("启动自更新辅助容器失败（HTTP %d）: %s", startCode, errfmt.ExtractDockerMessage(startRaw))
	}

	return &Result{
		Status:      StatusUpdating,
		Method:      MethodDocker,
		Message:     fmt.Sprintf("已拉取新镜像 %s 并启动自更新任务，实例将在数秒内平滑重连", targetImage),
		OldImage:    oldImage,
		TargetImage: targetImage,
		OldImageID:  oldImageID,
		NewImageID:  newImageID,
	}, nil
}

// BuildReplacementContainerSpec 从旧容器 Inspect 快照构造用于创建新版本容器的干净请求体与额外附着网络列表。
// 特别处理了 Docker Engine 常见约束（如 network_mode: host 禁止传入 Hostname/Domainname/NetworkingConfig、
// 清除旧容器动态 IP/MAC 避免冲突、保留全部环境变量/挂载/权限与 Compose 标签）。
func BuildReplacementContainerSpec(old *dockerInspectContainer, targetImage string) (body map[string]any, extraNetworks []string, err error) {
	if old == nil || old.Config == nil {
		return nil, nil, gerror.New("旧容器配置为空，无法构造重建参数")
	}
	body = make(map[string]any, len(old.Config)+2)
	for k, v := range old.Config {
		body[k] = v
	}
	body["Image"] = NormalizeImageRef(targetImage)

	hostCfg := make(map[string]any, len(old.HostConfig))
	for k, v := range old.HostConfig {
		hostCfg[k] = v
	}
	netMode, _ := hostCfg["NetworkMode"].(string)
	netModeLower := strings.ToLower(strings.TrimSpace(netMode))
	isSpecialNet := netModeLower == "host" || netModeLower == "none" || strings.HasPrefix(netModeLower, "container:")

	// host 网络模式下 Docker Engine 拒绝非空 Hostname/Domainname；普通桥接模式下若 Hostname 等于旧容器短 ID 也应重置
	if isSpecialNet {
		delete(body, "Hostname")
		delete(body, "Domainname")
	} else if hn, ok := body["Hostname"].(string); ok && len(old.ID) >= 12 && strings.TrimSpace(hn) == old.ID[:12] {
		delete(body, "Hostname")
	}

	body["HostConfig"] = hostCfg

	// 处理网络配置：非特殊网络模式下仅带入主网络（清除旧动态 IP/EndpointID/MacAddress），其余多网络创建后再逐个 connect
	if !isSpecialNet && len(old.NetworkSettings.Networks) > 0 {
		primaryNet := ""
		if netMode != "" && netMode != "default" {
			if _, exists := old.NetworkSettings.Networks[netMode]; exists {
				primaryNet = netMode
			}
		}
		if primaryNet == "" {
			for name := range old.NetworkSettings.Networks {
				primaryNet = name
				break
			}
		}
		if primaryNet != "" {
			ep := sanitizeEndpointConfig(old.NetworkSettings.Networks[primaryNet])
			body["NetworkingConfig"] = map[string]any{
				"EndpointsConfig": map[string]any{
					primaryNet: ep,
				},
			}
			for name := range old.NetworkSettings.Networks {
				if name != primaryNet {
					extraNetworks = append(extraNetworks, name)
				}
			}
		}
	}
	return body, extraNetworks, nil
}

func sanitizeEndpointConfig(raw map[string]any) map[string]any {
	out := map[string]any{}
	if aliases, ok := raw["Aliases"]; ok && aliases != nil {
		out["Aliases"] = aliases
	}
	if links, ok := raw["Links"]; ok && links != nil {
		out["Links"] = links
	}
	return out
}

// RunDockerHelper 在独立辅助容器内执行真正的原子容器替换与失败回滚流程。
func RunDockerHelper(ctx context.Context) error {
	sock := strings.TrimSpace(os.Getenv(envDockerSock))
	if sock == "" {
		sock = "/var/run/docker.sock"
	}
	oldID := strings.TrimSpace(os.Getenv(envUpdateOldContainer))
	targetImage := strings.TrimSpace(os.Getenv(envUpdateTargetImage))
	if oldID == "" || targetImage == "" {
		return gerror.New("自更新辅助容器缺少必要的环境变量参数")
	}
	drainSec := 2
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(envUpdateDrainSec))); err == nil && n >= 0 && n <= 30 {
		drainSec = n
	}
	if drainSec > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(drainSec) * time.Second):
		}
	}

	return runDockerHelperWithClient(ctx, newDockerClient(sock), oldID, targetImage, 5*time.Second)
}

func runDockerHelperWithClient(ctx context.Context, cli *dockerClient, oldID, targetImage string, verifyDuration time.Duration) error {
	oldInfo, err := cli.inspectContainer(ctx, oldID)
	if err != nil {
		return gerror.Wrap(err, "读取待更新容器配置失败")
	}
	origName := strings.TrimPrefix(strings.TrimSpace(oldInfo.Name), "/")
	if origName == "" {
		origName = "fndeck-updated-" + strconv.FormatInt(time.Now().Unix(), 10)
	}

	createBody, extraNets, err := BuildReplacementContainerSpec(oldInfo, targetImage)
	if err != nil {
		return err
	}

	rollbackName := fmt.Sprintf("%s-rollback-%d", origName, time.Now().Unix())
	rollbackOld := func(newID string) {
		if newID != "" {
			_, _, _ = cli.doJSON(context.Background(), http.MethodDelete, "/containers/"+url.PathEscape(newID)+"?force=true", nil)
		}
		_, _, _ = cli.doJSON(context.Background(), http.MethodPost, "/containers/"+url.PathEscape(oldInfo.ID)+"/rename?name="+url.QueryEscape(origName), nil)
		_, _, _ = cli.doJSON(context.Background(), http.MethodPost, "/containers/"+url.PathEscape(oldInfo.ID)+"/start", nil)
	}

	// 1. 优雅停止旧容器并重命名为回滚备份
	_, _, _ = cli.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(oldInfo.ID)+"/stop?t=10", nil)
	renCode, renRaw, renErr := cli.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(oldInfo.ID)+"/rename?name="+url.QueryEscape(rollbackName), nil)
	if renErr != nil || (renCode != http.StatusNoContent && renCode != http.StatusOK) {
		_, _, _ = cli.doJSON(context.Background(), http.MethodPost, "/containers/"+url.PathEscape(oldInfo.ID)+"/start", nil)
		return gerror.Newf("备份重命名旧容器失败（HTTP %d）: %v %s", renCode, renErr, errfmt.ExtractDockerMessage(renRaw))
	}

	// 2. 用原容器名与新镜像创建新容器
	cCode, cRaw, cErr := cli.doJSON(ctx, http.MethodPost, "/containers/create?name="+url.QueryEscape(origName), createBody)
	if cErr != nil || (cCode != http.StatusCreated && cCode != http.StatusOK) {
		rollbackOld("")
		return gerror.Newf("创建新版本容器失败（已自动回滚旧容器，HTTP %d）: %v %s", cCode, cErr, errfmt.ExtractDockerMessage(cRaw))
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err = json.Unmarshal(cRaw, &created); err != nil || strings.TrimSpace(created.ID) == "" {
		rollbackOld("")
		return gerror.New("解析新容器 ID 失败，已自动回滚旧容器")
	}

	// 3. 挂载额外网络（多网络 Compose 场景）
	for _, netName := range extraNets {
		ep := sanitizeEndpointConfig(oldInfo.NetworkSettings.Networks[netName])
		_, _, _ = cli.doJSON(ctx, http.MethodPost, "/networks/"+url.PathEscape(netName)+"/connect", map[string]any{
			"Container":      created.ID,
			"EndpointConfig": ep,
		})
	}

	// 4. 启动新容器
	sCode, sRaw, sErr := cli.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(created.ID)+"/start", nil)
	if sErr != nil || (sCode != http.StatusNoContent && sCode != http.StatusNotModified && sCode != http.StatusOK) {
		rollbackOld(created.ID)
		return gerror.Newf("启动新版本容器失败（已自动回滚旧容器，HTTP %d）: %v %s", sCode, sErr, errfmt.ExtractDockerMessage(sRaw))
	}

	// 5. 短周期存活核验：若新容器启动后迅速崩溃退出，立即自动回滚旧容器确保永不失联
	deadline := time.Now().Add(verifyDuration)
	for {
		checkInfo, iErr := cli.inspectContainer(ctx, created.ID)
		if iErr != nil || !checkInfo.State.Running || checkInfo.State.Restarting {
			rollbackOld(created.ID)
			return gerror.New("新版本容器启动后异常退出，已自动回滚并恢复旧容器运行")
		}
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(minDuration(time.Second, time.Until(deadline))):
		}
	}

	// 6. 新容器稳定运行：仅删除旧容器本身（绝不传 v=true，100% 保留持久化命名数据卷）
	_, _, _ = cli.doJSON(context.Background(), http.MethodDelete, "/containers/"+url.PathEscape(oldInfo.ID)+"?force=true", nil)
	fmt.Printf("fndeck 自更新完成：container=%s, image=%s\n", origName, targetImage)
	return nil
}

func minDuration(a, b time.Duration) time.Duration {
	if b <= 0 {
		return 10 * time.Millisecond
	}
	if a < b {
		return a
	}
	return b
}
