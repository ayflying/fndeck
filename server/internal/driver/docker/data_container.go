package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/service/errfmt"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	dataContainerLabelKey = "fndeck.managed"
	dataContainerLabelVal = "data"
)

var (
	safeDataNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{1,120}$`)
)

// ValidateDataContainerSpec 校验托管数据容器规格的安全红线：
// 1. 仅允许 fndeck- 前缀容器名与 fndeck_ 前缀命名卷，严禁挂载宿主机任意目录；
// 2. 仅允许官方或镜像加速源下的 postgres / redis 镜像；
// 3. 挂载目标路径限定为 /var/lib/postgresql/data 或 /data。
func ValidateDataContainerSpec(spec tunnel.DataContainerSpec) error {
	name := strings.TrimSpace(spec.ContainerName)
	if !strings.HasPrefix(name, "fndeck-") || !safeDataNameRe.MatchString(name) {
		return gerror.New("托管数据容器名必须以 fndeck- 开头且仅包含字母、数字、点、短横线或下划线")
	}
	vol := strings.TrimSpace(spec.VolumeName)
	if !strings.HasPrefix(vol, "fndeck_") || !safeDataNameRe.MatchString(vol) {
		return gerror.New("托管数据卷名必须以 fndeck_ 开头且禁止包含路径分隔符")
	}
	if spec.MountPath != "/var/lib/postgresql/data" && spec.MountPath != "/data" {
		return gerror.New("托管数据卷挂载路径仅允许 /var/lib/postgresql/data 或 /data")
	}
	img := strings.ToLower(strings.TrimSpace(spec.Image))
	if img == "" || (!strings.Contains(img, "postgres") && !strings.Contains(img, "redis")) {
		return gerror.New("托管数据容器镜像仅允许 PostgreSQL 或 Redis 镜像")
	}
	if len(spec.Ports) == 0 {
		return gerror.New("托管数据容器至少需要配置 1 个端口映射")
	}
	for _, p := range spec.Ports {
		if p.HostPort < 1 || p.HostPort > 65535 || p.ContainerPort < 1 || p.ContainerPort > 65535 {
			return gerror.New("托管数据容器端口必须在 1-65535 之间")
		}
	}
	return nil
}

// HandleDataContainerUp 在 Docker 宿主机上幂等创建或原地重建托管 PG / Redis 容器（始终保留数据卷不丢数据）。
func (d *Driver) HandleDataContainerUp(ctx context.Context, spec tunnel.DataContainerSpec) (*tunnel.DataContainerUpResult, error) {
	if err := ValidateDataContainerSpec(spec); err != nil {
		return nil, err
	}

	// 1. 若本地不存在镜像则先拉取（拉取使用较长超时防止首次下载超时）
	if err := d.ensureDataImage(ctx, spec.Image); err != nil {
		return nil, err
	}

	// 2. 确保命名数据卷已存在（存在时 Docker API 幂等返回 201）
	if _, _, err := d.dockerJSON(ctx, http.MethodPost, "/volumes/create", map[string]any{
		"Name": spec.VolumeName,
		"Labels": map[string]string{
			dataContainerLabelKey: dataContainerLabelVal,
		},
	}); err != nil {
		return nil, gerror.Wrap(err, "创建托管数据卷失败")
	}

	// 3. 若同名容器已存在，先停止并删除旧容器（保留数据卷实现参数/模式无损原地变更）
	if err := d.removeDataContainerIfExists(ctx, spec.ContainerName); err != nil {
		return nil, err
	}

	// 4. 构建标准 Docker 容器创建请求（严禁特权模式、严禁宿主机目录挂载）
	exposedPorts := make(map[string]struct{}, len(spec.Ports))
	portBindings := make(map[string][]map[string]string, len(spec.Ports))
	for _, p := range spec.Ports {
		key := fmt.Sprintf("%d/tcp", p.ContainerPort)
		exposedPorts[key] = struct{}{}
		portBindings[key] = []map[string]string{
			{
				"HostIp":   "0.0.0.0",
				"HostPort": fmt.Sprintf("%d", p.HostPort),
			},
		}
	}

	hostCfg := map[string]any{
		"Binds":        []string{fmt.Sprintf("%s:%s", spec.VolumeName, spec.MountPath)},
		"PortBindings": portBindings,
		"RestartPolicy": map[string]any{
			"Name": "unless-stopped",
		},
	}
	if spec.MemoryMB > 0 {
		// 为容器额外预留 128MB 缓冲，防止 Redis/PG 达到业务内存上限前被宿主机 OOM Killer 强杀
		limitBytes := int64(spec.MemoryMB+128) * 1024 * 1024
		hostCfg["Memory"] = limitBytes
	}

	payload := map[string]any{
		"Image":        spec.Image,
		"Env":          spec.Env,
		"ExposedPorts": exposedPorts,
		"Labels": map[string]string{
			dataContainerLabelKey: dataContainerLabelVal,
		},
		"HostConfig": hostCfg,
	}
	if len(spec.Entrypoint) > 0 {
		payload["Entrypoint"] = spec.Entrypoint
	}
	if len(spec.Cmd) > 0 {
		payload["Cmd"] = spec.Cmd
	}

	createPath := "/containers/create?name=" + url.QueryEscape(spec.ContainerName)
	code, raw, err := d.dockerJSON(ctx, http.MethodPost, createPath, payload)
	if err != nil || (code != http.StatusCreated && code != http.StatusOK) {
		detail := errfmt.ExtractDockerMessage(raw)
		if detail == "" && err != nil {
			detail = errfmt.Friendly(err)
		}
		return nil, gerror.Newf("创建托管数据容器 %s 失败：%s", spec.ContainerName, detail)
	}
	var createResp struct {
		ID string `json:"Id"`
	}
	_ = json.Unmarshal(raw, &createResp)

	if err = d.startContainer(ctx, spec.ContainerName); err != nil {
		// 启动失败（如宿主机端口冲突）时立刻回滚清理刚创建的空壳容器，避免留下 created 残留
		_ = d.removeDataContainerIfExists(context.Background(), spec.ContainerName)
		return nil, gerror.Wrapf(err, "启动托管数据容器 %s 失败", spec.ContainerName)
	}
	return &tunnel.DataContainerUpResult{
		ContainerID:   createResp.ID,
		ContainerName: spec.ContainerName,
		VolumeName:    spec.VolumeName,
		Status:        "running",
	}, nil
}

// HandleDataContainerRemove 停止并移除托管数据容器（仅允许操作 fndeck.managed=data 标签容器，默认保留数据卷）。
func (d *Driver) HandleDataContainerRemove(ctx context.Context, req tunnel.DataContainerRemoveRequest) error {
	name := strings.TrimSpace(req.ContainerName)
	if !strings.HasPrefix(name, "fndeck-") || !safeDataNameRe.MatchString(name) {
		return gerror.New("非法托管数据容器名")
	}
	if err := d.removeDataContainerIfExists(ctx, name); err != nil {
		return err
	}
	if req.RemoveVolume {
		vol := strings.TrimSpace(req.VolumeName)
		if strings.HasPrefix(vol, "fndeck_") && safeDataNameRe.MatchString(vol) {
			vCode, vRaw, vErr := d.dockerJSON(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(vol)+"?force=true", nil)
			if vErr != nil || (vCode != http.StatusNoContent && vCode != http.StatusOK && vCode != http.StatusNotFound) {
				return gerror.Newf("移除托管数据卷 %s 失败（HTTP %d）: %v %s", vol, vCode, vErr, strings.TrimSpace(string(vRaw)))
			}
		}
	}
	return nil
}

func (d *Driver) ensureDataImage(ctx context.Context, imageRef string) error {
	code, _, err := d.dockerJSON(ctx, http.MethodGet, "/images/"+url.PathEscape(imageRef)+"/json", nil)
	if err == nil && code == http.StatusOK {
		return nil
	}
	pullCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	pullClient := &http.Client{
		Transport: d.httpClient.Transport,
		Timeout:   180 * time.Second,
	}
	req, err := http.NewRequestWithContext(pullCtx, http.MethodPost, d.apiBase+"/images/create?fromImage="+url.QueryEscape(imageRef), nil)
	if err != nil {
		return err
	}
	resp, err := pullClient.Do(req)
	if err != nil {
		return gerror.Wrapf(err, "拉取镜像 %s 失败，可在表单中指定可用的镜像加速地址", imageRef)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if resp.StatusCode >= 400 {
		return gerror.Newf("拉取镜像 %s 失败：%s", imageRef, errfmt.ExtractDockerMessage(body))
	}
	return nil
}

func (d *Driver) removeDataContainerIfExists(ctx context.Context, containerName string) error {
	code, raw, err := d.dockerJSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(containerName)+"/json", nil)
	if err != nil {
		return err
	}
	if code == http.StatusNotFound {
		return nil
	}
	if code != http.StatusOK {
		return gerror.Newf("查询容器 %s 状态失败（HTTP %d）", containerName, code)
	}
	var info struct {
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
	}
	if json.Unmarshal(raw, &info) == nil {
		if info.Config.Labels[dataContainerLabelKey] != dataContainerLabelVal {
			return gerror.Newf("宿主机已存在同名非托管容器 %s，为防止误覆盖请更换容器名或端口", containerName)
		}
	}
	_, _, _ = d.dockerJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(containerName)+"/stop?t=10", nil)
	// v=true 仅清理容器附带的匿名卷，不会删除显式挂载的命名持久化卷
	delCode, delRaw, delErr := d.dockerJSON(ctx, http.MethodDelete, "/containers/"+url.PathEscape(containerName)+"?force=true&v=true", nil)
	if delErr != nil || (delCode != http.StatusNoContent && delCode != http.StatusOK && delCode != http.StatusNotFound) {
		return gerror.Newf("移除旧托管容器 %s 失败（HTTP %d）: %v %s", containerName, delCode, delErr, strings.TrimSpace(string(delRaw)))
	}
	return nil
}
