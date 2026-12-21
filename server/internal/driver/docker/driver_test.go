package docker

import (
	"fmt"
	"os"
	"path/filepath"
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
