package docker

import (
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
