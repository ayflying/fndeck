package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/consts"
)

// ValidatePythonRequirements 校验用户提交的 requirements.txt 内容，拦截危险 pip 选项与本地路径注入：
// - 禁止 -i / --index-url / --extra-index-url / --find-links / --trusted-host（防恶意私有源投毒）
// - 禁止 -e / --editable / -r / -c / file:// / 本地相对或绝对路径（防构建容器探测宿主机挂载点或执行本地任意代码）
// - 禁止直接 URL 源码包（http:// / https:// / git+ / svn+ / hg+ / bzr+），仅允许标准公共包名与版本约束。
func ValidatePythonRequirements(content string) error {
	for idx, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// 去掉行尾注释
		if hashIdx := strings.Index(line, " #"); hashIdx >= 0 {
			line = strings.TrimSpace(line[:hashIdx])
		}
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "-") {
			return gerror.Newf("requirements.txt 第 %d 行包含禁止的 pip 命令行选项（仅允许标准包名与版本约束）", idx+1)
		}
		for _, bad := range []string{"--index-url", "--extra-index-url", "--find-links", "--trusted-host", "--install-option", "--global-option", "--config-settings", "file:", "git+", "hg+", "svn+", "bzr+", "http://", "https://", "://", "..", "/"} {
			if strings.Contains(lower, bad) {
				return gerror.Newf("requirements.txt 第 %d 行包含禁止的外部 URL、自定义源或本地路径引用：%s", idx+1, bad)
			}
		}
	}
	return nil
}

// ensureDepsLayerAtomic 使用 singleflight + 独立临时目录原子切换构建共享依赖缓存层：
// 1. 防止多应用同时发版相同依赖哈希时发生并发写坏或半成品竞争；
// 2. Python 依赖在启动装包容器前先执行 ValidatePythonRequirements 安全审计；
// 3. 构建完成后收紧目录权限为 0o555 只读再原子重命名为正式缓存目录，消除 0o777 残留与跨应用污染风险。
func (d *Driver) ensureDepsLayerAtomic(ctx context.Context, imageRef, rt, codeDir, depsDir string) (hit bool, logs string, err error) {
	marker := filepath.Join(depsDir, ".ready")
	if _, statErr := os.Stat(marker); statErr == nil {
		return true, "命中本地依赖缓存：" + filepath.Base(depsDir) + "\n", nil
	}

	type depsBuildOutcome struct {
		hit  bool
		logs string
	}
	v, err, _ := d.depsGroup.Do(depsDir, func() (any, error) {
		if _, statErr := os.Stat(marker); statErr == nil {
			return depsBuildOutcome{hit: true, logs: "命中本地依赖缓存：" + filepath.Base(depsDir) + "\n"}, nil
		}
		if rt == consts.RuntimePython {
			reqPath := filepath.Join(codeDir, "requirements.txt")
			if raw, rErr := os.ReadFile(reqPath); rErr == nil {
				if vErr := ValidatePythonRequirements(string(raw)); vErr != nil {
					return depsBuildOutcome{}, vErr
				}
			}
		}

		// 在独立临时目录完成装包，成功且通过体积上限校验后再原子切换至 depsDir，失败时自动销毁不留脏目录
		tmpDir := fmt.Sprintf("%s.tmp-%d", depsDir, time.Now().UnixNano())
		installLog, installErr := d.buildDepsLayer(ctx, imageRef, rt, codeDir, tmpDir)
		if installErr != nil {
			_ = os.RemoveAll(tmpDir)
			return depsBuildOutcome{logs: installLog}, gerror.Wrap(installErr, "依赖安装失败（如含 C/C++ 编译或系统库需求，请改用自定义镜像轨道）")
		}
		_ = os.WriteFile(filepath.Join(tmpDir, ".ready"), []byte(time.Now().Format(time.RFC3339)), 0o444)
		_ = os.Chmod(tmpDir, 0o555)
		_ = os.RemoveAll(depsDir)
		if renErr := os.Rename(tmpDir, depsDir); renErr != nil {
			_ = os.RemoveAll(tmpDir)
			return depsBuildOutcome{logs: installLog}, gerror.Wrap(renErr, "切换依赖缓存目录失败")
		}
		return depsBuildOutcome{hit: false, logs: installLog}, nil
	})
	out, _ := v.(depsBuildOutcome)
	return out.hit, out.logs, err
}

// buildDepsLayer 启动强受限临时装包容器将依赖安装到临时缓存目录：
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
		cmd = []string{"sh", "-c", "cp /src/package.json /tmp/package.json && cd /tmp && npm install --omit=dev --no-audit --no-fund --ignore-scripts && if [ -d /tmp/node_modules ]; then cp -r /tmp/node_modules/. /deps/; fi"}
	case consts.RuntimeBun:
		cmd = []string{"sh", "-c", "cp /src/package.json /tmp/package.json && cd /tmp && bun install --production --no-save --ignore-scripts && if [ -d /tmp/node_modules ]; then cp -r /tmp/node_modules/. /deps/; fi"}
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
		tail := d.readContainerLogTail(context.Background(), builderName, 40)
		if tail != "" {
			return fmt.Sprintf("依赖安装容器退出码=%d\n%s\n", waitResp.StatusCode, tail), gerror.Newf("依赖安装退出码非零（%d）：%s", waitResp.StatusCode, firstMeaningfulLine(tail))
		}
		return fmt.Sprintf("依赖安装容器退出码=%d\n", waitResp.StatusCode), gerror.Newf("依赖安装退出码非零：%d", waitResp.StatusCode)
	}
	_ = os.Chmod(depsDir, 0o755)
	if totalSize, sizeErr := dirSizeBytes(depsDir); sizeErr == nil && totalSize > maxDepsDirBytes {
		return "", gerror.Newf("依赖安装产物超过单层上限（最大 %d MB）", maxDepsDirBytes/(1024*1024))
	}
	return "依赖安装完成并已写入节点缓存\n", nil
}
