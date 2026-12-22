package docker

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ayflying/fndeck/server/internal/consts"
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
