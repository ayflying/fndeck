package selfupdate

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestResolveTargetImage(t *testing.T) {
	// 1. 保留国内加速源 :latest 标签不变
	if got := ResolveTargetImage("ghcr.nju.edu.cn/ayflying/fndeck-agent:latest", "", "0.5.2", "ayflying/fndeck-agent:latest"); got != "ghcr.nju.edu.cn/ayflying/fndeck-agent:latest" {
		t.Fatalf("应保留国内镜像源与 latest 标签，实际=%q", got)
	}
	// 2. 固定语义版本标签升级时仅替换版本号，仍保留私有仓库前缀
	if got := ResolveTargetImage("registry.local:5000/fndeck/agent:0.5.1", "", "0.5.2", "ayflying/fndeck-agent:latest"); got != "registry.local:5000/fndeck/agent:0.5.2" {
		t.Fatalf("固定语义版本标签替换异常，实际=%q", got)
	}
	// 3. v 前缀语义版本保持 v 前缀
	if got := ResolveTargetImage("ghcr.io/ayflying/fndeck-gateway:v0.5.1", "", "0.5.2", "ghcr.io/ayflying/fndeck-gateway:latest"); got != "ghcr.io/ayflying/fndeck-gateway:v0.5.2" {
		t.Fatalf("带 v 前缀版本替换异常，实际=%q", got)
	}
	// 4. 显式指定目标镜像覆盖时优先采用并自动补齐 :latest
	if got := ResolveTargetImage("ayflying/fndeck-agent:0.5.1", "ghcr.nju.edu.cn/ayflying/fndeck-agent", "0.5.2", ""); got != "ghcr.nju.edu.cn/ayflying/fndeck-agent:latest" {
		t.Fatalf("显式目标镜像覆盖异常，实际=%q", got)
	}
	// 5. 当前镜像为空时回退默认镜像
	if got := ResolveTargetImage("", "", "0.5.2", "ayflying/fndeck-agent"); got != "ayflying/fndeck-agent:latest" {
		t.Fatalf("兜底默认镜像异常，实际=%q", got)
	}
}

func TestNeedsUpdate(t *testing.T) {
	cases := []struct {
		name                             string
		peerVer, peerCommit, hubVer, hubCommit string
		want                             bool
	}{
		{"语义版本落后", "0.5.0", "aaaa111", "0.5.1", "bbbb222", true},
		{"同版本不同构建提交", "0.5.1", "aaaa111", "0.5.1", "bbbb222", true},
		{"同版本同提交无需更新", "0.5.1", "bbbb222", "0.5.1", "bbbb222", false},
		{"旧版无提交元数据但Hub有提交", "0.5.1", "", "0.5.1", "bbbb222", true},
		{"极老Agent未上报版本号", "", "", "0.5.1", "", true},
		{"开发模式同版本无Commit不误触发", "0.5.1", "", "0.5.1", "", false},
		{"Hub为dev不触发", "0.5.0", "", "dev", "", false},
	}
	for _, tc := range cases {
		if got := NeedsUpdate(tc.peerVer, tc.peerCommit, tc.hubVer, tc.hubCommit); got != tc.want {
			t.Errorf("%s: NeedsUpdate(%q,%q,%q,%q)=%v, want %v", tc.name, tc.peerVer, tc.peerCommit, tc.hubVer, tc.hubCommit, got, tc.want)
		}
	}
}

func TestBuildReplacementContainerSpec_HostNetwork(t *testing.T) {
	old := &dockerInspectContainer{
		ID:   "1234567890abcdef1234567890abcdef",
		Name: "/fndeck-agent-8f899a",
		Config: map[string]any{
			"Hostname":   "feiniu-nas",
			"Domainname": "local",
			"Image":      "ghcr.nju.edu.cn/ayflying/fndeck-agent:latest",
			"Env":        []any{"FNDECK_NODE_UID=node-abc", "FNDECK_AGENT_TOKEN=secret"},
		},
		HostConfig: map[string]any{
			"NetworkMode": "host",
			"Binds":       []any{"/var/run/docker.sock:/var/run/docker.sock", "fndeck_work:/var/lib/fndeck"},
			"CapAdd":      []any{"NET_ADMIN"},
		},
	}
	old.NetworkSettings.Networks = map[string]map[string]any{
		"host": {"EndpointID": "ep1"},
	}
	body, extraNets, err := BuildReplacementContainerSpec(old, "ghcr.nju.edu.cn/ayflying/fndeck-agent:latest")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, hasHost := body["Hostname"]; hasHost {
		t.Fatalf("host 网络模式必须移除 Hostname 避免 Docker Engine 400 冲突")
	}
	if _, hasNet := body["NetworkingConfig"]; hasNet {
		t.Fatalf("host 网络模式不应写入 NetworkingConfig")
	}
	if len(extraNets) != 0 {
		t.Fatalf("host 网络模式不应存在 extraNetworks: %v", extraNets)
	}
	if body["Image"] != "ghcr.nju.edu.cn/ayflying/fndeck-agent:latest" {
		t.Fatalf("镜像未正确设置: %v", body["Image"])
	}
}

func TestTriggerAndHelperDockerSelfUpdate_SuccessAndRollback(t *testing.T) {
	var (
		mu              sync.Mutex
		pulledImage     string
		pulledImageID   = "sha256:newimage111"
		newContainerRun = true
		renamedNames    []string
		startedIDs      []string
		deletedIDs      []string
		helperStarted   bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_ping":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("OK"))
		case r.Method == http.MethodPost && r.URL.Path == "/images/create":
			pulledImage = r.URL.Query().Get("fromImage")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"Status: Downloaded newer image"}` + "\n"))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			_ = json.NewEncoder(w).Encode(map[string]any{"Id": pulledImageID})
		case r.Method == http.MethodGet && r.URL.Path == "/containers/old-agent-id/json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Id":    "old-agent-id",
				"Name":  "/fndeck-agent-test",
				"Image": "sha256:oldimage000",
				"State": map[string]any{"Running": true},
				"Config": map[string]any{
					"Image": "ghcr.nju.edu.cn/ayflying/fndeck-agent:latest",
					"Env":   []string{"FNDECK_NODE_UID=node-1"},
				},
				"HostConfig": map[string]any{
					"NetworkMode": "host",
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/containers/new-agent-id/json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Id":    "new-agent-id",
				"Name":  "/fndeck-agent-test",
				"State": map[string]any{"Running": newContainerRun, "Restarting": false},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/containers/create":
			name := r.URL.Query().Get("name")
			w.WriteHeader(http.StatusCreated)
			if strings.Contains(name, "updater") {
				_ = json.NewEncoder(w).Encode(map[string]any{"Id": "helper-id"})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"Id": "new-agent-id"})
			}
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/start"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/containers/"), "/start")
			startedIDs = append(startedIDs, id)
			if id == "helper-id" {
				helperStarted = true
			}
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/stop"):
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/rename"):
			renamedNames = append(renamedNames, r.URL.Query().Get("name"))
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/containers/"):
			id := strings.TrimPrefix(r.URL.Path, "/containers/")
			deletedIDs = append(deletedIDs, id)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	opts := Options{
		Component:    "agent",
		UID:          "node-1",
		DockerSocket: srv.URL,
		BinaryPath:   "/app/fndeck-agent",
		DefaultImage: "ayflying/fndeck-agent:latest",
	}
	capInfo := Capability{
		Capable:      true,
		Method:       MethodDocker,
		RunningImage: "ghcr.nju.edu.cn/ayflying/fndeck-agent:latest",
		ContainerID:  "old-agent-id",
	}

	// 场景 1：镜像已是最新，不重启
	pulledImageID = "sha256:oldimage000"
	res, err := triggerDockerSelfUpdate(context.Background(), opts, capInfo, Request{})
	if err != nil {
		t.Fatalf("expected up_to_date without error, got %v", err)
	}
	if res.Status != StatusUpToDate {
		t.Fatalf("expected StatusUpToDate, got %q", res.Status)
	}

	// 场景 2：有新镜像，拉起 helper
	pulledImageID = "sha256:newimage111"
	res, err = triggerDockerSelfUpdate(context.Background(), opts, capInfo, Request{})
	if err != nil {
		t.Fatalf("trigger failed: %v", err)
	}
	if res.Status != StatusUpdating || !helperStarted {
		t.Fatalf("expected updating and helperStarted=true, got status=%q helper=%v", res.Status, helperStarted)
	}
	if pulledImage != "ghcr.nju.edu.cn/ayflying/fndeck-agent:latest" {
		t.Fatalf("expected preserved mirror image, got %q", pulledImage)
	}

	// 场景 3：Helper 正常替换并清理旧容器
	cli := newDockerClient(srv.URL)
	if err := runDockerHelperWithClient(context.Background(), cli, "old-agent-id", pulledImage, 30*time.Millisecond); err != nil {
		t.Fatalf("helper replacement failed: %v", err)
	}
	if len(deletedIDs) == 0 || deletedIDs[len(deletedIDs)-1] != "old-agent-id" {
		t.Fatalf("expected old container removed after healthy start, deletedIDs=%v", deletedIDs)
	}

	// 场景 4：新容器启动后崩溃，自动回滚并重新拉起旧容器
	mu.Lock()
	newContainerRun = false
	startedIDs = nil
	renamedNames = nil
	deletedIDs = nil
	mu.Unlock()
	err = runDockerHelperWithClient(context.Background(), cli, "old-agent-id", pulledImage, 30*time.Millisecond)
	if err == nil {
		t.Fatalf("expected error when new container exits abnormally")
	}
	mu.Lock()
	defer mu.Unlock()
	foundRollbackStart := false
	for _, id := range startedIDs {
		if id == "old-agent-id" {
			foundRollbackStart = true
		}
	}
	if !foundRollbackStart {
		t.Fatalf("expected old container restarted on rollback, startedIDs=%v", startedIDs)
	}
	if len(renamedNames) < 2 || renamedNames[len(renamedNames)-1] != "fndeck-agent-test" {
		t.Fatalf("expected old container renamed back to original name, renamedNames=%v", renamedNames)
	}
}
