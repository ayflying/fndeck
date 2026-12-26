package knative

import (
	"testing"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func TestBuildKnativeServiceManifest(t *testing.T) {
	spec := tunnel.ReleaseSpec{
		AppID:          7,
		WorkspaceSlug:  "alice",
		AppSlug:        "score-board",
		ReleaseID:      12,
		Mode:           consts.AppModeCode,
		Runtime:        consts.RuntimeNode,
		ArtifactURL:    "https://fn.example.com/internal/artifacts/download?path=x",
		ArtifactSHA256: "abc123",
		EntryPoint:     "index.js",
		ContainerPort:  8080,
		EnvVars:        map[string]string{"PORT": "8080", "API_KEY": "secret"},
		MinScale:       0,
		MaxScale:       5,
		Concurrency:    20,
		IdleTimeoutSec: 300,
		CPUCores:       0.5,
		MemoryMB:       256,
		TimeoutSec:     30,
	}

	manifest := BuildKnativeServiceManifest("fndeck-ws-alice", spec, "fndeck/runtime-node:latest")
	if manifest["apiVersion"] != "serving.knative.dev/v1" || manifest["kind"] != "Service" {
		t.Fatalf("Knative APIVersion/Kind 不正确: %+v", manifest)
	}
	specMap := manifest["spec"].(map[string]any)
	tplMap := specMap["template"].(map[string]any)
	metaMap := tplMap["metadata"].(map[string]any)
	ann := metaMap["annotations"].(map[string]string)

	if ann["autoscaling.knative.dev/min-scale"] != "0" || ann["autoscaling.knative.dev/max-scale"] != "5" {
		t.Fatalf("Knative 扩缩容注解不符合预期: %+v", ann)
	}
	if ann["fndeck.release-id"] != "12" {
		t.Fatalf("缺少发布版本触发注解: %+v", ann)
	}
	podSpec := tplMap["spec"].(map[string]any)
	if podSpec["automountServiceAccountToken"] != false {
		t.Fatalf("Knative Pod 必须禁用 automountServiceAccountToken，实际=%v", podSpec["automountServiceAccountToken"])
	}
	if podSpec["terminationGracePeriodSeconds"] != 30 {
		t.Fatalf("默认 terminationGracePeriodSeconds 应为 30，实际=%v", podSpec["terminationGracePeriodSeconds"])
	}
	containers := podSpec["containers"].([]map[string]any)
	secCtx := containers[0]["securityContext"].(map[string]any)
	if secCtx["runAsNonRoot"] != true || secCtx["runAsUser"] != 10001 {
		t.Fatalf("code 模式容器必须以非 root UID 10001 运行，实际=%+v", secCtx)
	}
	envs := containers[0]["env"].([]map[string]any)
	hasInstanceID := false
	for _, e := range envs {
		if e["name"] == "PORT" {
			t.Fatalf("Knative 保留变量 PORT 不应出现在容器 env 列表中")
		}
		if e["name"] == "FNDECK_INSTANCE_ID" {
			hasInstanceID = true
		}
	}
	if !hasInstanceID {
		t.Fatalf("Knative 容器 env 缺少自动注入的 FNDECK_INSTANCE_ID")
	}
}

func TestResolveKnativeRuntimeImage(t *testing.T) {
	if got := resolveCodeRuntimeImage(consts.RuntimeBun); got != "ayflying/fndeck-runtime-bun:latest" {
		t.Fatalf("Knative bun 默认镜像不符: %s", got)
	}
	t.Setenv("FNDECK_RUNTIME_BUN_IMAGE", "ghcr.io/custom/fndeck-runtime-bun:test")
	if got := resolveCodeRuntimeImage(consts.RuntimeBun); got != "ghcr.io/custom/fndeck-runtime-bun:test" {
		t.Fatalf("Knative bun 镜像环境变量覆盖未生效: %s", got)
	}
}

func TestBuildKnativeServiceManifestImageModeCapabilities(t *testing.T) {
	spec := tunnel.ReleaseSpec{
		AppID:         8,
		WorkspaceSlug: "alice",
		AppSlug:       "web-nginx",
		ReleaseID:     15,
		Mode:          consts.AppModeImage,
		ImageRef:      "nginx:alpine",
		ContainerPort: 80,
		MinScale:      1,
		MaxScale:      2,
	}
	manifest := BuildKnativeServiceManifest("fndeck-ws-alice", spec, "nginx:alpine")
	podSpec := manifest["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	containers := podSpec["containers"].([]map[string]any)
	secCtx := containers[0]["securityContext"].(map[string]any)
	if _, hasRunAsNonRoot := secCtx["runAsNonRoot"]; hasRunAsNonRoot {
		t.Fatalf("image 模式不应强制 runAsNonRoot，实际=%+v", secCtx)
	}
	caps := secCtx["capabilities"].(map[string]any)
	added, ok := caps["add"].([]string)
	if !ok || len(added) == 0 {
		t.Fatalf("image 模式应授予最小运行能力集，实际=%+v", caps)
	}
}
