package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// mockDockerRollingEngine 模拟 Docker Engine 与真实本地健康检查端口，用于精确验证滚动更新时序、并发峰值与失败回滚。
type mockDockerRollingEngine struct {
	mu              sync.Mutex
	failStartPrefix string // 若容器名包含该前缀，则启动后立刻模拟异常退出
	failPull        bool
	pullCount       int
	events          []string
	runningCount    int
	minRunning      int
	maxRunning      int
	containers      map[string]*mockContainerState
}

type mockContainerState struct {
	name    string
	port    int
	running bool
	exited  bool
	srv     *http.Server
	ln      net.Listener
}

func newMockDockerRollingEngine(t *testing.T) (*mockDockerRollingEngine, *httptest.Server) {
	t.Helper()
	eng := &mockDockerRollingEngine{
		minRunning: 1 << 30,
		containers: make(map[string]*mockContainerState),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/images/") && strings.HasSuffix(r.URL.Path, "/json"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"Id":"sha256:mock-img"}`))
			return

		case r.Method == http.MethodPost && r.URL.Path == "/images/create":
			eng.mu.Lock()
			eng.pullCount++
			fail := eng.failPull
			eng.mu.Unlock()
			w.WriteHeader(http.StatusOK)
			if fail {
				_, _ = w.Write([]byte(`{"error":"pull access denied"}` + "\n"))
				return
			}
			_, _ = w.Write([]byte(`{"status":"Status: Image is up to date"}` + "\n"))
			return

		case r.Method == http.MethodPost && r.URL.Path == "/containers/create":
			name := r.URL.Query().Get("name")
			raw, _ := io.ReadAll(r.Body)
			var payload struct {
				HostConfig struct {
					PortBindings map[string][]struct {
						HostPort string `json:"HostPort"`
					} `json:"PortBindings"`
				} `json:"HostConfig"`
			}
			_ = json.Unmarshal(raw, &payload)
			port := 0
			for _, bindings := range payload.HostConfig.PortBindings {
				if len(bindings) > 0 {
					port, _ = strconv.Atoi(bindings[0].HostPort)
					break
				}
			}
			eng.mu.Lock()
			eng.containers[name] = &mockContainerState{name: name, port: port}
			eng.events = append(eng.events, "create:"+name)
			eng.mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"Id":"` + name + `"}`))
			return

		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/containers/") && strings.HasSuffix(r.URL.Path, "/start"):
			name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/containers/"), "/start")
			eng.mu.Lock()
			c := eng.containers[name]
			shouldFail := eng.failStartPrefix != "" && strings.Contains(name, eng.failStartPrefix)
			if c != nil {
				if shouldFail {
					c.running = false
					c.exited = true
				} else {
					ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", c.port))
					if err == nil {
						mux := http.NewServeMux()
						mux.HandleFunc("/__health", func(hw http.ResponseWriter, _ *http.Request) {
							hw.WriteHeader(http.StatusOK)
							_, _ = hw.Write([]byte("ok"))
						})
						mux.HandleFunc("/__drain", func(hw http.ResponseWriter, _ *http.Request) {
							hw.WriteHeader(http.StatusOK)
						})
						mux.HandleFunc("/", func(hw http.ResponseWriter, _ *http.Request) {
							hw.WriteHeader(http.StatusOK)
							_, _ = hw.Write([]byte("ok"))
						})
						s := &http.Server{Handler: mux}
						c.ln = ln
						c.srv = s
						go func() { _ = s.Serve(ln) }()
					}
					c.running = true
					c.exited = false
					eng.runningCount++
					if eng.runningCount > eng.maxRunning {
						eng.maxRunning = eng.runningCount
					}
					if eng.runningCount < eng.minRunning {
						eng.minRunning = eng.runningCount
					}
				}
			}
			eng.events = append(eng.events, "start:"+name)
			eng.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return

		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/containers/") && strings.HasSuffix(r.URL.Path, "/stop"):
			name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/containers/"), "/stop")
			eng.mu.Lock()
			if c := eng.containers[name]; c != nil && c.running {
				c.running = false
				c.exited = true
				if c.srv != nil {
					_ = c.srv.Close()
				}
				if c.ln != nil {
					_ = c.ln.Close()
				}
				eng.runningCount--
				if eng.runningCount < eng.minRunning {
					eng.minRunning = eng.runningCount
				}
			}
			eng.events = append(eng.events, "stop:"+name)
			eng.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return

		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/containers/"):
			name := strings.TrimPrefix(r.URL.Path, "/containers/")
			eng.mu.Lock()
			if c := eng.containers[name]; c != nil {
				if c.running {
					c.running = false
					eng.runningCount--
				}
				if c.srv != nil {
					_ = c.srv.Close()
				}
				if c.ln != nil {
					_ = c.ln.Close()
				}
				delete(eng.containers, name)
			}
			eng.events = append(eng.events, "remove:"+name)
			eng.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return

		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/containers/") && strings.HasSuffix(r.URL.Path, "/json"):
			name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/containers/"), "/json")
			eng.mu.Lock()
			c := eng.containers[name]
			eng.mu.Unlock()
			if c == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			if c.exited {
				_, _ = w.Write([]byte(`{"State":{"Running":false,"Status":"exited","ExitCode":1,"OOMKilled":false}}`))
				return
			}
			_, _ = w.Write([]byte(`{"State":{"Running":true,"Status":"running","ExitCode":0,"OOMKilled":false}}`))
			return

		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/containers/") && strings.HasSuffix(r.URL.Path, "/logs"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("Error: startup crash simulation\n"))
			return

		case r.Method == http.MethodGet && r.URL.Path == "/containers/json":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[]`))
			return

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(func() {
		eng.mu.Lock()
		for _, c := range eng.containers {
			if c.srv != nil {
				_ = c.srv.Close()
			}
			if c.ln != nil {
				_ = c.ln.Close()
			}
		}
		eng.mu.Unlock()
		srv.Close()
	})
	return eng, srv
}

func TestDockerRollingUpdateMultiReplicaZeroDowntime(t *testing.T) {
	ctx := context.Background()
	eng, srv := newMockDockerRollingEngine(t)

	drv := &Driver{
		nodeUID:     "node-roll-1",
		workDir:     t.TempDir(),
		hostWorkDir: t.TempDir(),
		httpClient:  srv.Client(),
		apiBase:     srv.URL,
		apps:        make(map[int64]*managedApp),
	}

	// 1. 发布 v1（3 副本）
	v1Spec := tunnel.ReleaseSpec{
		AppID:         101,
		WorkspaceSlug: "ws",
		AppSlug:       "game",
		ReleaseID:     1,
		VersionNo:     1,
		Mode:          consts.AppModeImage,
		ImageRef:      "demo/game:v1",
		ContainerPort: 8080,
		MinScale:      3,
		MaxScale:      5,
		DrainGraceSec: 5,
	}
	res1, err := drv.HandleApplyRelease(ctx, v1Spec)
	if err != nil || res1.Status != consts.AppStatusRunning || res1.Replicas != 3 {
		t.Fatalf("v1 首次发布应启动 3 副本: res=%+v err=%v", res1, err)
	}

	// 重置统计基线，专门观测 v1 -> v2 的滚动过程
	eng.mu.Lock()
	eng.events = nil
	eng.minRunning = eng.runningCount
	eng.maxRunning = eng.runningCount
	eng.mu.Unlock()

	// 2. 滚动更新到 v2（3 副本）
	v2Spec := v1Spec
	v2Spec.ReleaseID = 2
	v2Spec.VersionNo = 2
	v2Spec.ImageRef = "demo/game:v2"
	v2Spec.PullAlways = true

	res2, err := drv.HandleApplyRelease(ctx, v2Spec)
	if err != nil || res2.Status != consts.AppStatusRunning || res2.Replicas != 3 {
		t.Fatalf("v2 滚动更新应保持 3 副本就绪: res=%+v err=%v", res2, err)
	}

	eng.mu.Lock()
	minRun := eng.minRunning
	maxRun := eng.maxRunning
	curRun := eng.runningCount
	pullCnt := eng.pullCount
	events := append([]string(nil), eng.events...)
	eng.mu.Unlock()

	// 验证 maxUnavailable=0 与 maxSurge=1：全程在线副本数 >= 3 且峰值 <= 4
	if minRun < 3 {
		t.Fatalf("滚动期间出现可用副本低于 3 的停机窗口: minRunning=%d events=%v", minRun, events)
	}
	if maxRun > 4 {
		t.Fatalf("多实例滚动应逐个替换维持 maxSurge=1（峰值<=4），实际 maxRunning=%d events=%v", maxRun, events)
	}
	if curRun != 3 {
		t.Fatalf("滚动完成后最终运行副本应为 3，实际=%d", curRun)
	}
	if pullCnt != 1 {
		t.Fatalf("v2 设置 PullAlways=true 时应主动拉取镜像 1 次，实际=%d", pullCnt)
	}

	// 验证严格顺序：第一个 v2 容器的 start 必须早于任何一个 v1 容器的 stop
	firstV2Start, firstV1Stop := -1, -1
	for i, ev := range events {
		if firstV2Start < 0 && strings.HasPrefix(ev, "start:fndeck-app-101-v2-") {
			firstV2Start = i
		}
		if firstV1Stop < 0 && strings.HasPrefix(ev, "stop:fndeck-app-101-v1-") {
			firstV1Stop = i
		}
	}
	if firstV2Start < 0 || firstV1Stop < 0 || firstV2Start > firstV1Stop {
		t.Fatalf("必须先启动新版本容器成功再停旧容器: firstV2Start=%d firstV1Stop=%d events=%v", firstV2Start, firstV1Stop, events)
	}

	// 验证内存副本列表仅剩 3 个 v2 副本且 spec 已切换为 v2
	drv.mu.RLock()
	st := drv.apps[101]
	drv.mu.RUnlock()
	if st.spec.VersionNo != 2 || len(st.replicas) != 3 {
		t.Fatalf("最终状态异常: version=%d replicas=%d", st.spec.VersionNo, len(st.replicas))
	}
	for _, r := range st.replicas {
		if r.releaseID != 2 || !r.running || r.draining {
			t.Fatalf("最终副本应全部为健康运行的 v2: %+v", r)
		}
	}
}

func TestDockerRollingUpdateCanaryFailurePreservesOldReplicas(t *testing.T) {
	ctx := context.Background()
	eng, srv := newMockDockerRollingEngine(t)

	drv := &Driver{
		nodeUID:     "node-roll-2",
		workDir:     t.TempDir(),
		hostWorkDir: t.TempDir(),
		httpClient:  srv.Client(),
		apiBase:     srv.URL,
		apps:        make(map[int64]*managedApp),
	}

	// 先发布健康的 v1（2 副本）
	v1Spec := tunnel.ReleaseSpec{
		AppID:         102,
		WorkspaceSlug: "ws",
		AppSlug:       "api",
		ReleaseID:     10,
		VersionNo:     1,
		Mode:          consts.AppModeImage,
		ImageRef:      "demo/api:v1",
		ContainerPort: 8080,
		MinScale:      2,
		MaxScale:      4,
	}
	if _, err := drv.HandleApplyRelease(ctx, v1Spec); err != nil {
		t.Fatalf("v1 发布失败: %v", err)
	}

	// 模拟 v2 容器启动即崩溃
	eng.mu.Lock()
	eng.failStartPrefix = "-v2-"
	eng.events = nil
	eng.mu.Unlock()

	v2Spec := v1Spec
	v2Spec.ReleaseID = 11
	v2Spec.VersionNo = 2
	v2Spec.ImageRef = "demo/api:v2-bad"
	if _, err := drv.HandleApplyRelease(ctx, v2Spec); err == nil {
		t.Fatalf("v2 启动崩溃时必须返回错误")
	}

	// 核验：所有 v1 副本零停机、未被 stop/drain，且 st.spec 保持 v1 未被污染
	eng.mu.Lock()
	for _, ev := range eng.events {
		if strings.HasPrefix(ev, "stop:fndeck-app-102-v1-") || strings.HasPrefix(ev, "remove:fndeck-app-102-v1-") {
			t.Fatalf("v2 失败时绝不允许停用或删除 v1 旧容器: events=%v", eng.events)
		}
	}
	curRun := eng.runningCount
	eng.mu.Unlock()
	if curRun != 2 {
		t.Fatalf("v2 失败回滚后旧版本 2 个副本应全部保持运行，实际 running=%d", curRun)
	}

	drv.mu.RLock()
	st := drv.apps[102]
	drv.mu.RUnlock()
	if st.spec.VersionNo != 1 || st.imageRef != "demo/api:v1" {
		t.Fatalf("v2 失败时不得污染旧版 spec/imageRef: ver=%d img=%s", st.spec.VersionNo, st.imageRef)
	}
	if len(st.replicas) != 2 {
		t.Fatalf("应仅保留 2 个 v1 旧副本，实际=%d", len(st.replicas))
	}
	for _, r := range st.replicas {
		if r.releaseID != 10 || !r.running || r.draining {
			t.Fatalf("旧副本状态应完全未受影响: %+v", r)
		}
	}
}

func TestDockerRollingUpdateMinScaleZeroWithRunningOldReplica(t *testing.T) {
	ctx := context.Background()
	eng, srv := newMockDockerRollingEngine(t)

	drv := &Driver{
		nodeUID:     "node-roll-3",
		workDir:     t.TempDir(),
		hostWorkDir: t.TempDir(),
		httpClient:  srv.Client(),
		apiBase:     srv.URL,
		apps:        make(map[int64]*managedApp),
	}

	// MinScale=0 的应用先启动 1 个运行中 v1 副本（模拟已被流量唤醒）
	v1Spec := tunnel.ReleaseSpec{
		AppID:         103,
		WorkspaceSlug: "ws",
		AppSlug:       "fn-lazy",
		ReleaseID:     20,
		VersionNo:     1,
		Mode:          consts.AppModeImage,
		ImageRef:      "demo/lazy:v1",
		ContainerPort: 8080,
		MinScale:      0,
		MaxScale:      2,
	}
	if _, err := drv.HandleApplyRelease(ctx, v1Spec); err != nil {
		t.Fatalf("v1 冷备发布失败: %v", err)
	}
	// 模拟首包唤醒 v1 到 running
	if _, err := drv.selectOrScaleReplica(ctx, 103, "", ""); err != nil {
		t.Fatalf("唤醒 v1 失败: %v", err)
	}

	eng.mu.Lock()
	eng.minRunning = eng.runningCount
	eng.events = nil
	eng.mu.Unlock()

	// 发版 v2（仍为 MinScale=0），因为已有 1 个在跑旧容器，必须先拉起健康 v2 再停 v1
	v2Spec := v1Spec
	v2Spec.ReleaseID = 21
	v2Spec.VersionNo = 2
	v2Spec.ImageRef = "demo/lazy:v2"
	res, err := drv.HandleApplyRelease(ctx, v2Spec)
	if err != nil {
		t.Fatalf("v2 更新失败: %v", err)
	}
	if res.Status != consts.AppStatusRunning || res.Replicas != 1 {
		t.Fatalf("旧容器在跑时，哪怕 MinScale=0 更新后也应由新容器热接管: res=%+v", res)
	}
	eng.mu.Lock()
	minRun := eng.minRunning
	eng.mu.Unlock()
	if minRun < 1 {
		t.Fatalf("更新过程中运行副本数不得跌落到 0（停机），实际 minRunning=%d", minRun)
	}
}

func TestDockerRollingUpdatePullFailureKeepsOldContainerAlive(t *testing.T) {
	ctx := context.Background()
	eng, srv := newMockDockerRollingEngine(t)

	drv := &Driver{
		nodeUID:     "node-roll-4",
		workDir:     t.TempDir(),
		hostWorkDir: t.TempDir(),
		httpClient:  srv.Client(),
		apiBase:     srv.URL,
		apps:        make(map[int64]*managedApp),
	}

	v1Spec := tunnel.ReleaseSpec{
		AppID:         104,
		WorkspaceSlug: "ws",
		AppSlug:       "img-latest",
		ReleaseID:     30,
		VersionNo:     1,
		Mode:          consts.AppModeImage,
		ImageRef:      "demo/app:latest",
		ContainerPort: 8080,
		MinScale:      1,
		MaxScale:      2,
	}
	if _, err := drv.HandleApplyRelease(ctx, v1Spec); err != nil {
		t.Fatalf("v1 发布失败: %v", err)
	}

	// 模拟同 tag :latest 更新时拉取失败
	eng.mu.Lock()
	eng.failPull = true
	eng.mu.Unlock()

	v2Spec := v1Spec
	v2Spec.ReleaseID = 31
	v2Spec.VersionNo = 2
	v2Spec.PullAlways = true
	if _, err := drv.HandleApplyRelease(ctx, v2Spec); err == nil {
		t.Fatalf("镜像拉取失败时必须返回错误")
	}

	// 旧容器应仍在运行且计数为 1
	eng.mu.Lock()
	curRun := eng.runningCount
	eng.mu.Unlock()
	if curRun != 1 {
		t.Fatalf("拉取新镜像失败时旧容器必须保持运行，实际 running=%d", curRun)
	}
	// 等待后台可能残留的异步操作确认无误删
	time.Sleep(50 * time.Millisecond)
	drv.mu.RLock()
	st := drv.apps[104]
	drv.mu.RUnlock()
	if st == nil || len(st.replicas) != 1 || !st.replicas[0].running || st.replicas[0].draining {
		t.Fatalf("旧容器状态不应被改变: %+v", st)
	}
}
