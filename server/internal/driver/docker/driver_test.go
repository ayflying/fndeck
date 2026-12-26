package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func TestExtractContainerIDFromProcText(t *testing.T) {
	want := "5a5da1b3e5291234567890abcdef1234567890abcdef1234567890abcdef1234"
	mountInfo := "812 790 259:2 /var/lib/docker/containers/" + want + "/hostname /etc/hostname rw,relatime - ext4 /dev/nvme0n1p2 rw\n"
	if got := extractContainerIDFromProcText(mountInfo); got != want {
		t.Fatalf("mountinfo parse mismatch: got=%q want=%q", got, want)
	}

	cgroup := "0::/system.slice/docker-" + want + ".scope\n"
	if got := extractContainerIDFromProcText(cgroup); got != want {
		t.Fatalf("cgroup parse mismatch: got=%q want=%q", got, want)
	}

	if got := extractContainerIDFromProcText("0::/user.slice/session-1.scope\n"); got != "" {
		t.Fatalf("expected empty on bare metal cgroup, got %q", got)
	}
}

func TestToHostPathForNamedVolume(t *testing.T) {
	d := &Driver{
		workDir:     "/var/lib/fndeck",
		hostWorkDir: "/vol1/docker/volumes/fndeck-agent_fndeck_work/_data",
	}
	got := d.toHostPath(filepath.Join("/var/lib/fndeck", "apps", "app-12-v3"))
	want := "/vol1/docker/volumes/fndeck-agent_fndeck_work/_data/apps/app-12-v3"
	if got != want {
		t.Fatalf("toHostPath mismatch: got=%q want=%q", got, want)
	}

	// 同路径旧绑定保持不变
	dSame := &Driver{workDir: "/var/lib/fndeck", hostWorkDir: "/var/lib/fndeck"}
	in := filepath.Join("/var/lib/fndeck", "apps", "app-1-v1")
	if dSame.toHostPath(in) != in {
		t.Fatalf("same hostWorkDir should keep path unchanged")
	}
}

func TestResolveCodeRuntimeImage(t *testing.T) {
	if got := resolveCodeRuntimeImage(consts.RuntimeNode); got != defaultNodeImage {
		t.Fatalf("node 默认镜像不符: %s", got)
	}
	if got := resolveCodeRuntimeImage(consts.RuntimeBun); got != defaultBunImage {
		t.Fatalf("bun 默认镜像不符: %s", got)
	}
	if got := resolveCodeRuntimeImage(consts.RuntimePython); got != defaultPythonImage {
		t.Fatalf("python 默认镜像不符: %s", got)
	}
	t.Setenv("FNDECK_RUNTIME_BUN_IMAGE", "ghcr.io/custom/fndeck-runtime-bun:1.0.0")
	if got := resolveCodeRuntimeImage(consts.RuntimeBun); got != "ghcr.io/custom/fndeck-runtime-bun:1.0.0" {
		t.Fatalf("bun 自定义镜像覆盖未生效: %s", got)
	}
}

func TestPruneAndRemoveAppCodeDirs(t *testing.T) {
	appsRoot := t.TempDir()
	for v := 1; v <= 7; v++ {
		if err := os.MkdirAll(filepath.Join(appsRoot, fmt.Sprintf("app-9-v%d", v)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// 其他应用的目录绝不能误删
	otherDir := filepath.Join(appsRoot, "app-10-v1")
	if err := os.MkdirAll(otherDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 当前挂载的是回滚后的 v1，最多保留 5 个：应保留 v7、v6、v5、v4 和正在挂载的 v1，清理 v3、v2
	keepV1 := filepath.Join(appsRoot, "app-9-v1")
	pruneAppCodeDirs(appsRoot, 9, keepV1, 5)
	for _, wantExist := range []string{"app-9-v7", "app-9-v6", "app-9-v5", "app-9-v4", "app-9-v1", "app-10-v1"} {
		if _, err := os.Stat(filepath.Join(appsRoot, wantExist)); err != nil {
			t.Fatalf("目录 %s 不应被清理: %v", wantExist, err)
		}
	}
	for _, wantGone := range []string{"app-9-v3", "app-9-v2"} {
		if _, err := os.Stat(filepath.Join(appsRoot, wantGone)); !os.IsNotExist(err) {
			t.Fatalf("旧版本目录 %s 应已被清理", wantGone)
		}
	}

	// 删除应用时应清理 app-9 的全部版本目录，但不影响 app-10
	removeAllAppCodeDirs(appsRoot, 9)
	if _, err := os.Stat(keepV1); !os.IsNotExist(err) {
		t.Fatalf("删除应用后 app-9-v1 应已清理")
	}
	if _, err := os.Stat(otherDir); err != nil {
		t.Fatalf("其他应用目录 app-10-v1 不应受影响: %v", err)
	}
}

func TestEnsureImageAutoPullAndStreamErrors(t *testing.T) {
	ctx := context.Background()

	// 场景 1：本地缺失镜像 -> 自动触发 /images/create 并完整消费超 256KB 进度流后本地校验通过
	var present atomic.Bool
	var pullCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			if present.Load() {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"Id":"sha256:abc"}`))
			} else {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"message":"No such image"}`))
			}
		case r.Method == http.MethodPost && r.URL.Path == "/images/create":
			pullCalls.Add(1)
			w.WriteHeader(http.StatusOK)
			// 写入超过 300KB 的进度行，验证不会提前截断
			chunk := `{"status":"Downloading","progress":"` + strings.Repeat("=", 100) + `"}` + "\n"
			for i := 0; i < 2500; i++ {
				_, _ = w.Write([]byte(chunk))
			}
			_, _ = w.Write([]byte(`{"status":"Status: Downloaded newer image"}` + "\n"))
			present.Store(true)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	drv := &Driver{
		httpClient: srv.Client(),
		apiBase:    srv.URL,
	}
	pulled, err := drv.ensureImage(ctx, defaultBunImage)
	if err != nil || !pulled || pullCalls.Load() != 1 {
		t.Fatalf("首次缺镜像应自动拉取成功: pulled=%v calls=%d err=%v", pulled, pullCalls.Load(), err)
	}

	// 场景 2：本地已存在镜像 -> 直接命中不重复拉取
	pulled2, err := drv.ensureImage(ctx, defaultBunImage)
	if err != nil || pulled2 || pullCalls.Load() != 1 {
		t.Fatalf("本地已有镜像不应重复拉取: pulled=%v calls=%d err=%v", pulled2, pullCalls.Load(), err)
	}

	// 场景 3：HTTP 200 但 NDJSON 流内包含 manifest unknown 错误 -> 必须识别为失败
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errorDetail":{"message":"manifest unknown"},"error":"manifest unknown"}` + "\n"))
	}))
	defer errSrv.Close()

	errDrv := &Driver{
		httpClient: errSrv.Client(),
		apiBase:    errSrv.URL,
	}
	if _, err := errDrv.ensureImage(ctx, "ayflying/nonexistent:latest"); err == nil {
		t.Fatalf("流内返回 manifest unknown 时必须报错")
	}
}

func TestNormalizeImageRef(t *testing.T) {
	cases := map[string]string{
		"nginx":                            "nginx:latest",
		"traefik/whoami":                   "traefik/whoami:latest",
		"registry.local:5000/team/app":     "registry.local:5000/team/app:latest",
		"registry.local:5000/team/app:1.2": "registry.local:5000/team/app:1.2",
		"nginx:alpine":                     "nginx:alpine",
		"nginx@sha256:abcdef":              "nginx@sha256:abcdef",
	}
	for in, want := range cases {
		if got := normalizeImageRef(in); got != want {
			t.Fatalf("normalizeImageRef(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCreateContainerPayloadCodeVsImage(t *testing.T) {
	ctx := context.Background()
	var lastPayload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		lastPayload = nil
		_ = json.Unmarshal(raw, &lastPayload)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"Id":"cid-test"}`))
	}))
	defer srv.Close()

	work := t.TempDir()
	codeDir := filepath.Join(work, "apps", "app-3-v1")
	depsDir := filepath.Join(work, "deps-cache", "node-abc")
	_ = os.MkdirAll(codeDir, 0o755)
	_ = os.MkdirAll(depsDir, 0o755)

	drv := &Driver{
		workDir:     work,
		hostWorkDir: work,
		httpClient:  srv.Client(),
		apiBase:     srv.URL,
	}

	// 1. Node code 模式：必须同时挂载 /app/deps/node_modules 与 /app/code/node_modules，且保持只读根层与 10001 非 root
	err := drv.createContainerWithL4(ctx, "c-node", "r0", defaultNodeImage, tunnel.ReleaseSpec{
		AppID: 3, Mode: consts.AppModeCode, Runtime: consts.RuntimeNode, ContainerPort: 8080,
	}, codeDir, depsDir, 38080, "127.0.0.1", nil)
	if err != nil {
		t.Fatalf("create code container failed: %v", err)
	}
	if lastPayload["User"] != "10001:10001" {
		t.Fatalf("code 模式必须使用 10001:10001 非 root，实际=%v", lastPayload["User"])
	}
	hc := lastPayload["HostConfig"].(map[string]any)
	if hc["ReadonlyRootfs"] != true {
		t.Fatalf("code 模式必须开启 ReadonlyRootfs=true，实际=%v", hc["ReadonlyRootfs"])
	}
	if _, hasCapAdd := hc["CapAdd"]; hasCapAdd {
		t.Fatalf("code 模式禁止 CapAdd，实际=%v", hc["CapAdd"])
	}
	bindsRaw := hc["Binds"].([]any)
	hasCodeNodeModules := false
	for _, b := range bindsRaw {
		if strings.HasSuffix(b.(string), ":/app/code/node_modules:ro") {
			hasCodeNodeModules = true
		}
	}
	if !hasCodeNodeModules {
		t.Fatalf("Node code 模式缺少 /app/code/node_modules:ro 叠加挂载（会导致 ESM import 找不到依赖），binds=%v", bindsRaw)
	}
	if fi, statErr := os.Stat(filepath.Join(codeDir, "node_modules")); statErr != nil || !fi.IsDir() {
		t.Fatalf("codeDir 下应预先创建 node_modules 挂载点目录: err=%v", statErr)
	}

	// 2. Custom OCI image 模式：允许可写根层 + 最小运行能力集 + 保留 Cmd 与自定义端口
	err = drv.createContainerWithL4(ctx, "c-img", "r0", "nginx:alpine", tunnel.ReleaseSpec{
		AppID: 99, Mode: consts.AppModeImage, ImageRef: "nginx:alpine", ContainerPort: 80, Command: []string{"nginx", "-g", "daemon off;"},
	}, "", "", 38081, "127.0.0.1", nil)
	if err != nil {
		t.Fatalf("create image container failed: %v", err)
	}
	if _, hasUser := lastPayload["User"]; hasUser {
		t.Fatalf("image 模式不应强行覆盖镜像默认 User，实际=%v", lastPayload["User"])
	}
	hcImg := lastPayload["HostConfig"].(map[string]any)
	if hcImg["ReadonlyRootfs"] != false {
		t.Fatalf("image 模式应允许可写根层（ReadonlyRootfs=false），实际=%v", hcImg["ReadonlyRootfs"])
	}
	capAdd, ok := hcImg["CapAdd"].([]any)
	if !ok || len(capAdd) < 5 {
		t.Fatalf("image 模式应授予最小兼容能力集，实际=%v", hcImg["CapAdd"])
	}
	if _, ok := lastPayload["Cmd"].([]any); !ok {
		t.Fatalf("image 模式应保留自定义启动 Cmd，实际=%v", lastPayload["Cmd"])
	}
}

func TestWaitContainerReadyFastFailAndImageRootFallback(t *testing.T) {
	ctx := context.Background()

	// 场景 1：容器崩溃立即退出 -> 应在 <2s 内快速失败并附带日志摘要，而非死等超时
	dockerMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/json"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"State":{"Running":false,"Status":"exited","ExitCode":1,"OOMKilled":false}}`))
		case strings.HasSuffix(r.URL.Path, "/logs"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("[fndeck-node] 启动失败: Error [ERR_MODULE_NOT_FOUND]: Cannot find package 'nanoid'\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer dockerMock.Close()

	drv := &Driver{httpClient: dockerMock.Client(), apiBase: dockerMock.URL}
	freePort, err := pickFreeLocalPort()
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	waitErr := drv.waitContainerReady(ctx, "c-crash", freePort, consts.AppModeCode, 10*time.Second)
	if waitErr == nil || !strings.Contains(waitErr.Error(), "exit_code=1") || !strings.Contains(waitErr.Error(), "ERR_MODULE_NOT_FOUND") {
		t.Fatalf("崩溃容器应返回退出码与日志摘要，实际=%v", waitErr)
	}
	if time.Since(started) > 3*time.Second {
		t.Fatalf("崩溃容器未快速失败，耗时=%v", time.Since(started))
	}

	// 场景 2：自定义镜像对 /__health 返回 500，但对 / 返回 200 -> 应正常判为就绪
	appMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/__health" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("welcome nginx"))
	}))
	defer appMock.Close()
	appPort := appMock.Listener.Addr().(*net.TCPAddr).Port
	if err := drv.waitContainerReady(ctx, "", appPort, consts.AppModeImage, 3*time.Second); err != nil {
		t.Fatalf("自定义镜像根路径 200 应判定就绪，实际=%v", err)
	}
}
