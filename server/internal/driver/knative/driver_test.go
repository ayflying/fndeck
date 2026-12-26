package knative

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
	probe, ok := containers[0]["readinessProbe"].(map[string]any)
	if !ok || probe["tcpSocket"] == nil {
		t.Fatalf("image 模式应配置 tcpSocket readinessProbe，实际=%+v", containers[0]["readinessProbe"])
	}
	if containers[0]["imagePullPolicy"] != "IfNotPresent" {
		t.Fatalf("固定 tag 非 PullAlways 时应为 IfNotPresent，实际=%v", containers[0]["imagePullPolicy"])
	}

	// PullAlways=true 或 :latest 镜像应使用 Always 拉取策略
	spec.PullAlways = true
	manifestAlways := BuildKnativeServiceManifest("fndeck-ws-alice", spec, "nginx:latest")
	cAlways := manifestAlways["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["containers"].([]map[string]any)[0]
	if cAlways["imagePullPolicy"] != "Always" {
		t.Fatalf("PullAlways=true 时 imagePullPolicy 必须为 Always，实际=%v", cAlways["imagePullPolicy"])
	}
}

func TestWaitServiceRevisionReadyAndFailure(t *testing.T) {
	ctx := context.Background()

	// 场景 1：首次查询 observedGeneration 未追上，第 2 次追上且 Ready=True
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		w.WriteHeader(http.StatusOK)
		if n == 1 {
			_, _ = w.Write([]byte(`{"status":{"observedGeneration":1,"latestCreatedRevisionName":"fn-app-00001","latestReadyRevisionName":"fn-app-00001","conditions":[{"type":"Ready","status":"True"}]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":{"observedGeneration":2,"latestCreatedRevisionName":"fn-app-00002","latestReadyRevisionName":"fn-app-00002","conditions":[{"type":"Ready","status":"True"}]}}`))
	}))
	defer srv.Close()

	drv := &Driver{apiServer: srv.URL, httpClient: srv.Client()}
	rev, err := drv.waitServiceRevisionReady(ctx, "fndeck-ws-a", "fn-app", 2, 5*time.Second)
	if err != nil || rev != "fn-app-00002" {
		t.Fatalf("应等到 generation=2 且返回 fn-app-00002，实际 rev=%q err=%v", rev, err)
	}

	// 场景 2：新 Revision 发生 RevisionFailed -> 立即报错（旧 Revision 保持承接流量）
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":{"observedGeneration":3,"latestCreatedRevisionName":"fn-app-00003","latestReadyRevisionName":"fn-app-00002","conditions":[{"type":"Ready","status":"False","reason":"RevisionFailed","message":"container exited with code 1"}]}}`))
	}))
	defer failSrv.Close()

	failDrv := &Driver{apiServer: failSrv.URL, httpClient: failSrv.Client()}
	if _, err := failDrv.waitServiceRevisionReady(ctx, "fndeck-ws-a", "fn-app", 3, 5*time.Second); err == nil || !strings.Contains(err.Error(), "旧版本已保留在线服务") {
		t.Fatalf("新 Revision 失败应立即报错并提示旧版本保留，实际=%v", err)
	}
}
