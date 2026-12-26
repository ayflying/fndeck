// Package knative 实现面向 K3s + Knative Serving 集群的弹性云函数驱动。
// 核心特性：
// 1. 直接对接 Kubernetes REST API（自动适配集群内 ServiceAccount 或自定义 API 地址），零臃肿依赖；
// 2. 按 Workspace 自动创建隔离 Namespace、ResourceQuota、LimitRange 与 NetworkPolicy；
// 3. 下发标准 serving.knative.dev/v1 Service CRD，完整支持 0→N 并发自动扩缩容与零停机 Revision 切流；
// 4. 支持经由 Agent 加密隧道转发业务流量至集群内 Kourier/Knative 入口，内网 K3s 亦免公网端口暴露。
package knative

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	serviceAccountTokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	serviceAccountCAPath    = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
	defaultKourierAddr      = "kourier-internal.kourier-system.svc.cluster.local:80"
)

// Config 定义 K3s Knative 驱动初始化参数。
type Config struct {
	NodeUID     string // 算力节点唯一标识（自动注入容器环境变量 FNDECK_NODE_UID）
	APIServer   string // 如 https://kubernetes.default.svc
	BearerToken string // 若留空则自动读取 InCluster ServiceAccount Token
	CACertPath  string // CA 证书路径（集群内默认自动加载）
	InsecureTLS bool   // 仅用于内网自签名测试集群
	KourierAddr string // 集群内 Knative 入口地址（默认 kourier.kourier-system.svc.cluster.local:80）
}

// Driver 为 K3s + Knative Serving 驱动实现。
type Driver struct {
	nodeUID     string
	apiServer   string
	token       string
	kourierAddr string
	httpClient  *http.Client
}

// New 创建 K3s + Knative 驱动实例。
func New(cfg Config) (*Driver, error) {
	apiServer := strings.TrimRight(strings.TrimSpace(cfg.APIServer), "/")
	if apiServer == "" {
		host := os.Getenv("KUBERNETES_SERVICE_HOST")
		port := os.Getenv("KUBERNETES_SERVICE_PORT")
		if host != "" && port != "" {
			apiServer = fmt.Sprintf("https://%s:%s", host, port)
		} else {
			apiServer = "https://127.0.0.1:6443"
		}
	}

	token := strings.TrimSpace(cfg.BearerToken)
	if token == "" {
		if b, err := os.ReadFile(serviceAccountTokenPath); err == nil {
			token = strings.TrimSpace(string(b))
		}
	}

	tlsCfg := &tls.Config{InsecureSkipVerify: cfg.InsecureTLS}
	caPath := cfg.CACertPath
	if caPath == "" {
		caPath = serviceAccountCAPath
	}
	if caBytes, err := os.ReadFile(caPath); err == nil {
		pool := x509.NewCertPool()
		if pool.AppendCertsFromPEM(caBytes) {
			tlsCfg.RootCAs = pool
		}
	}

	kourier := strings.TrimSpace(cfg.KourierAddr)
	if kourier == "" {
		kourier = defaultKourierAddr
	}

	return &Driver{
		nodeUID:     strings.TrimSpace(cfg.NodeUID),
		apiServer:   apiServer,
		token:       token,
		kourierAddr: kourier,
		httpClient: &http.Client{
			Timeout:   30 * time.Second,
			Transport: &http.Transport{TLSClientConfig: tlsCfg},
		},
	}, nil
}

func (d *Driver) Start(_ context.Context) error { return nil }
func (d *Driver) Stop(_ context.Context) error  { return nil }

// HandleApplyRelease 创建/确保工作空间隔离命名空间，并下发 Knative Service CRD 实现 0→N 弹性发布。
func (d *Driver) HandleApplyRelease(ctx context.Context, spec tunnel.ReleaseSpec) (*tunnel.ApplyReleaseResult, error) {
	ns := workspaceNamespace(spec.WorkspaceSlug)
	if err := d.ensureWorkspaceIsolation(ctx, ns); err != nil {
		return nil, err
	}

	imageRef := spec.ImageRef
	if spec.Mode == consts.AppModeCode {
		imageRef = resolveCodeRuntimeImage(spec.Runtime)
	}

	if d.nodeUID != "" {
		envCopy := make(map[string]string, len(spec.EnvVars)+1)
		for k, v := range spec.EnvVars {
			envCopy[k] = v
		}
		envCopy["FNDECK_NODE_UID"] = d.nodeUID
		spec.EnvVars = envCopy
	}
	ksvc := BuildKnativeServiceManifest(ns, spec, imageRef)
	svcName := knativeServiceName(spec.AppSlug)

	// 先查是否存在，存在则 PATCH 更新触发新 Revision，不存在则 POST 创建
	getURL := fmt.Sprintf("%s/apis/serving.knative.dev/v1/namespaces/%s/services/%s", d.apiServer, ns, svcName)
	statusCode, _, err := d.k8sRequest(ctx, http.MethodGet, getURL, nil, "")
	if err != nil {
		return nil, err
	}

	var (
		writeCode int
		raw       []byte
	)
	if statusCode == http.StatusNotFound {
		createURL := fmt.Sprintf("%s/apis/serving.knative.dev/v1/namespaces/%s/services", d.apiServer, ns)
		writeCode, raw, err = d.k8sRequest(ctx, http.MethodPost, createURL, ksvc, "application/json")
	} else {
		writeCode, raw, err = d.k8sRequest(ctx, http.MethodPatch, getURL, ksvc, "application/merge-patch+json")
	}
	if err != nil {
		return nil, err
	}
	if writeCode < 200 || writeCode >= 300 {
		return nil, gerror.Newf("下发 Knative Service 失败 (status=%d): %s", writeCode, string(raw))
	}

	// 解析本次提交后的目标 generation，轮询等待新 Revision 通过 readinessProbe 且 Ready=True 后再回报成功；
	// 在新 Revision 就绪前，Knative Serving 自动将 100% 流量保留在旧 Revision 上实现零停机切换。
	var writtenMeta struct {
		Metadata struct {
			Generation int64 `json:"generation"`
		} `json:"metadata"`
	}
	_ = json.Unmarshal(raw, &writtenMeta)
	readyRev, waitErr := d.waitServiceRevisionReady(ctx, ns, svcName, writtenMeta.Metadata.Generation, 90*time.Second)
	if waitErr != nil {
		return nil, waitErr
	}

	appStatus := consts.AppStatusSleeping
	if spec.MinScale >= 1 {
		appStatus = consts.AppStatusRunning
	}
	return &tunnel.ApplyReleaseResult{
		Status:   appStatus,
		Replicas: spec.MinScale,
		BuildLogs: fmt.Sprintf(
			"已同步 Knative Service %s/%s（revision=%s, minScale=%d, maxScale=%d, concurrency=%d）",
			ns, svcName, readyRev, spec.MinScale, spec.MaxScale, spec.Concurrency,
		),
	}, nil
}

// waitServiceRevisionReady 轮询 Knative Service 状态，直到 observedGeneration >= targetGeneration
// 且 Ready 条件为 True（新 Pod 已启动并通过 readinessProbe，流量已平滑切至新 Revision）；
// 若新 Revision 明确失败（如镜像拉取失败/容器崩溃），立即中止并保留旧 Revision 继续对外服务。
func (d *Driver) waitServiceRevisionReady(
	ctx context.Context,
	ns, svcName string,
	targetGen int64,
	timeout time.Duration,
) (string, error) {
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	deadline := time.Now().Add(timeout)
	getURL := fmt.Sprintf("%s/apis/serving.knative.dev/v1/namespaces/%s/services/%s", d.apiServer, ns, svcName)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		code, raw, err := d.k8sRequest(ctx, http.MethodGet, getURL, nil, "")
		if err == nil && code == http.StatusOK {
			var svc struct {
				Status struct {
					ObservedGeneration      int64  `json:"observedGeneration"`
					LatestCreatedRevision   string `json:"latestCreatedRevisionName"`
					LatestReadyRevisionName string `json:"latestReadyRevisionName"`
					Conditions              []struct {
						Type    string `json:"type"`
						Status  string `json:"status"`
						Reason  string `json:"reason"`
						Message string `json:"message"`
					} `json:"conditions"`
				} `json:"status"`
			}
			if json.Unmarshal(raw, &svc) == nil && (targetGen == 0 || svc.Status.ObservedGeneration >= targetGen) {
				for _, cond := range svc.Status.Conditions {
					if cond.Type != "Ready" {
						continue
					}
					switch cond.Status {
					case "True":
						if svc.Status.LatestCreatedRevision == "" || svc.Status.LatestReadyRevisionName == svc.Status.LatestCreatedRevision {
							return svc.Status.LatestReadyRevisionName, nil
						}
					case "False":
						// 排除仍在创建/探活中的瞬态 Reason，遇到明确致命错误立即失败（旧 Revision 保持承接 100% 流量）
						if isKnativeTerminalFailureReason(cond.Reason) {
							msg := strings.TrimSpace(cond.Message)
							if msg == "" {
								msg = cond.Reason
							}
							return "", gerror.Newf("Knative 新版本启动失败（旧版本已保留在线服务）：%s", msg)
						}
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(1 * time.Second):
		}
	}
	return "", gerror.Newf("等待 Knative 新版本就绪超时（旧版本仍在线服务）：%s/%s", ns, svcName)
}

func isKnativeTerminalFailureReason(reason string) bool {
	switch strings.TrimSpace(reason) {
	case "RevisionFailed", "ContainerMissing", "ProgressDeadlineExceeded", "ExitCodeNonZero", "CrashLoopBackOff", "ImagePullBackOff":
		return true
	default:
		return false
	}
}

// HandleDeleteApp 删除对应命名空间中的 Knative Service。
func (d *Driver) HandleDeleteApp(ctx context.Context, req tunnel.DeleteAppRequest) error {
	ns := workspaceNamespace(req.WorkspaceSlug)
	svcName := knativeServiceName(req.AppSlug)
	delURL := fmt.Sprintf("%s/apis/serving.knative.dev/v1/namespaces/%s/services/%s", d.apiServer, ns, svcName)
	code, _, err := d.k8sRequest(ctx, http.MethodDelete, delURL, nil, "")
	if err != nil {
		return err
	}
	if code == http.StatusNotFound || (code >= 200 && code < 300) {
		return nil
	}
	return gerror.Newf("删除 Knative Service 返回异常状态码：%d", code)
}

// HandleGetLogs 查询目标 Knative Service 对应最新 Pod 的运行日志。
func (d *Driver) HandleGetLogs(ctx context.Context, req tunnel.GetLogsRequest) (*tunnel.GetLogsResult, error) {
	ns := workspaceNamespace(req.WorkspaceSlug)
	svcName := knativeServiceName(req.AppSlug)
	lines := req.Lines
	if lines <= 0 {
		lines = 100
	}

	podsURL := fmt.Sprintf("%s/api/v1/namespaces/%s/pods?labelSelector=serving.knative.dev/service=%s", d.apiServer, ns, svcName)
	code, raw, err := d.k8sRequest(ctx, http.MethodGet, podsURL, nil, "")
	if err != nil || code != http.StatusOK {
		return &tunnel.GetLogsResult{Lines: []string{}}, nil
	}
	var podList struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		} `json:"items"`
	}
	_ = json.Unmarshal(raw, &podList)
	if len(podList.Items) == 0 {
		return &tunnel.GetLogsResult{Lines: []string{"当前应用已缩容至 0 实例，无活跃 Pod 日志"}}, nil
	}

	podName := podList.Items[len(podList.Items)-1].Metadata.Name
	logURL := fmt.Sprintf("%s/api/v1/namespaces/%s/pods/%s/log?container=user-container&tailLines=%d", d.apiServer, ns, podName, lines)
	code, logRaw, err := d.k8sRequest(ctx, http.MethodGet, logURL, nil, "")
	if err != nil || code != http.StatusOK {
		return &tunnel.GetLogsResult{Lines: []string{}}, nil
	}
	text := strings.TrimRight(string(logRaw), "\n")
	if text == "" {
		return &tunnel.GetLogsResult{Lines: []string{}}, nil
	}
	return &tunnel.GetLogsResult{Lines: strings.Split(text, "\n")}, nil
}

// HandleProxyStream 通过集群内 Kourier 入口转发隧道流量至目标 Knative Service（自动触发 0→N 唤醒与扩容）。
// 关键点：Kourier 按 Host 头匹配 Knative Route，因此将外部泛域名 Host 改写为集群内标准 Service 域名
// fn-<app>.fndeck-ws-<ws>.svc.cluster.local，实现外部域名与集群内部域名的彻底解耦。
func (d *Driver) HandleProxyStream(_ context.Context, hdr tunnel.ProxyHeader, stream net.Conn, buffered io.Reader) error {
	br := bufio.NewReader(buffered)
	req, err := http.ReadRequest(br)
	if err != nil {
		return gerror.Wrap(err, "解析隧道内 HTTP 请求失败")
	}
	defer req.Body.Close()

	knativeHost := fmt.Sprintf("%s.%s.svc.cluster.local", knativeServiceName(hdr.AppSlug), workspaceNamespace(hdr.WorkspaceSlug))
	req.Host = knativeHost
	req.URL.Host = knativeHost

	upstream, err := net.DialTimeout("tcp", d.kourierAddr, 10*time.Second)
	if err != nil {
		return gerror.Wrap(err, "连接集群内 Knative Kourier 入口失败")
	}
	defer upstream.Close()

	if err = req.Write(upstream); err != nil {
		return gerror.Wrap(err, "向 Knative Kourier 转发请求失败")
	}
	resp, err := http.ReadResponse(bufio.NewReader(upstream), req)
	if err != nil {
		return gerror.Wrap(err, "读取 Knative Kourier 响应失败")
	}
	defer resp.Body.Close()
	return resp.Write(stream)
}

func (d *Driver) CollectHeartbeat(_ context.Context) tunnel.HeartbeatPayload {
	return tunnel.HeartbeatPayload{
		Arch: runtime.GOARCH,
		Metrics: map[string]any{
			"driver": consts.DriverK3sKnative,
		},
	}
}

// knativeReservedEnv 列出 Knative Serving 准入校验禁止显式注入的保留环境变量。
var knativeReservedEnv = map[string]struct{}{
	"PORT":            {},
	"K_SERVICE":       {},
	"K_REVISION":      {},
	"K_CONFIGURATION": {},
}

// BuildKnativeServiceManifest 构造符合 Knative Serving v1 规范的 Service 清单（独立函数便于单测核验）。
func BuildKnativeServiceManifest(ns string, spec tunnel.ReleaseSpec, imageRef string) map[string]any {
	envList := make([]map[string]any, 0, len(spec.EnvVars)+6)
	for k, v := range spec.EnvVars {
		if _, reserved := knativeReservedEnv[strings.ToUpper(strings.TrimSpace(k))]; reserved {
			continue
		}
		envList = append(envList, map[string]any{"name": k, "value": v})
	}
	// 通过 Kubernetes Downward API 注入 Pod 名称作为 FNDECK_INSTANCE_ID，与纯 Docker 驱动契约保持一致
	envList = append(envList, map[string]any{
		"name": "FNDECK_INSTANCE_ID",
		"valueFrom": map[string]any{
			"fieldRef": map[string]string{"fieldPath": "metadata.name"},
		},
	})
	if spec.ArtifactURL != "" {
		envList = append(envList,
			map[string]any{"name": "FNDECK_ARTIFACT_URL", "value": spec.ArtifactURL},
			map[string]any{"name": "FNDECK_ARTIFACT_SHA256", "value": spec.ArtifactSHA256},
			map[string]any{"name": "FNDECK_DEPS_HASH", "value": spec.DepsHash},
			map[string]any{"name": "FNDECK_ENTRY_POINT", "value": spec.EntryPoint},
		)
	}

	port := spec.ContainerPort
	if port <= 0 {
		port = 8080
	}
	cpuMilli := int(spec.CPUCores * 1000)
	if cpuMilli <= 0 {
		cpuMilli = 500
	}
	memMB := spec.MemoryMB
	if memMB <= 0 {
		memMB = 256
	}
	idleSec := spec.IdleTimeoutSec
	if idleSec <= 0 {
		idleSec = 300
	}
	concurrency := spec.Concurrency
	if concurrency <= 0 {
		concurrency = 20
	}
	timeoutSec := spec.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	drainGraceSec := spec.DrainGraceSec
	if drainGraceSec < 5 {
		drainGraceSec = 30
	}
	if drainGraceSec > 300 {
		drainGraceSec = 300
	}

	caps := map[string]any{
		"drop": []string{"ALL"},
	}
	if spec.Mode == consts.AppModeImage {
		// 自定义镜像按需授予最小兼容能力（允许 nginx 等标准镜像监听 80 端口与降权运行）
		caps["add"] = []string{"CHOWN", "SETGID", "SETUID", "NET_BIND_SERVICE", "DAC_OVERRIDE"}
	}
	containerSecCtx := map[string]any{
		"allowPrivilegeEscalation": false,
		"readOnlyRootFilesystem":   false, // 热加载镜像在容器内 /tmp 解压代码包
		"capabilities":             caps,
	}
	if spec.Mode == consts.AppModeCode {
		containerSecCtx["runAsNonRoot"] = true
		containerSecCtx["runAsUser"] = 10001
		containerSecCtx["runAsGroup"] = 10001
	}

	pullPolicy := "IfNotPresent"
	if spec.PullAlways || (spec.Mode == consts.AppModeImage && strings.HasSuffix(strings.TrimSpace(imageRef), ":latest")) {
		pullPolicy = "Always"
	}

	// 为容器配置标准就绪探针，保证 Knative 仅在新 Pod 真正开始服务后才切流并优雅回收旧 Revision
	var readinessProbe map[string]any
	if spec.Mode == consts.AppModeCode {
		readinessProbe = map[string]any{
			"httpGet": map[string]any{
				"path": "/__health",
				"port": port,
			},
			"periodSeconds":    2,
			"timeoutSeconds":   2,
			"failureThreshold": 15,
		}
	} else {
		readinessProbe = map[string]any{
			"tcpSocket": map[string]any{
				"port": port,
			},
			"periodSeconds":    2,
			"timeoutSeconds":   2,
			"failureThreshold": 15,
		}
	}

	container := map[string]any{
		"name":            "user-container",
		"image":           imageRef,
		"imagePullPolicy": pullPolicy,
		"ports":           []map[string]any{{"containerPort": port}},
		"env":             envList,
		"readinessProbe":  readinessProbe,
		"resources": map[string]any{
			"limits": map[string]string{
				"cpu":    fmt.Sprintf("%dm", cpuMilli),
				"memory": fmt.Sprintf("%dMi", memMB),
			},
			"requests": map[string]string{
				"cpu":    "50m",
				"memory": "64Mi",
			},
		},
		"securityContext": containerSecCtx,
	}
	if len(spec.Command) > 0 {
		container["command"] = spec.Command
	}

	return map[string]any{
		"apiVersion": "serving.knative.dev/v1",
		"kind":       "Service",
		"metadata": map[string]any{
			"name":      knativeServiceName(spec.AppSlug),
			"namespace": ns,
			"labels": map[string]string{
				"fndeck.managed":   "true",
				"fndeck.workspace": spec.WorkspaceSlug,
				"fndeck.app":       spec.AppSlug,
			},
		},
		"spec": map[string]any{
			"template": map[string]any{
				"metadata": map[string]any{
					"annotations": map[string]string{
						"autoscaling.knative.dev/min-scale":                          fmt.Sprintf("%d", spec.MinScale),
						"autoscaling.knative.dev/max-scale":                          fmt.Sprintf("%d", spec.MaxScale),
						"autoscaling.knative.dev/target":                             fmt.Sprintf("%d", concurrency),
						"autoscaling.knative.dev/scale-to-zero-pod-retention-period": fmt.Sprintf("%ds", idleSec),
						"fndeck.release-id":                                          fmt.Sprintf("%d", spec.ReleaseID),
					},
				},
				"spec": map[string]any{
					"automountServiceAccountToken": false,
					"securityContext": map[string]any{
						"seccompProfile": map[string]any{
							"type": "RuntimeDefault",
						},
					},
					"timeoutSeconds":                timeoutSec,
					"terminationGracePeriodSeconds": drainGraceSec,
					"containerConcurrency":          concurrency,
					"containers":           []map[string]any{container},
				},
			},
		},
	}
}

// ensureWorkspaceIsolation 按工作空间自动保障 Namespace、ResourceQuota 与 NetworkPolicy 就绪。
func (d *Driver) ensureWorkspaceIsolation(ctx context.Context, ns string) error {
	nsManifest := map[string]any{
		"apiVersion": "v1",
		"kind":       "Namespace",
		"metadata": map[string]any{
			"name": ns,
			"labels": map[string]string{
				"fndeck.managed": "true",
			},
		},
	}
	_, _, _ = d.k8sRequest(ctx, http.MethodPost, d.apiServer+"/api/v1/namespaces", nsManifest, "application/json")

	quotaManifest := map[string]any{
		"apiVersion": "v1",
		"kind":       "ResourceQuota",
		"metadata":   map[string]any{"name": "fndeck-workspace-quota", "namespace": ns},
		"spec": map[string]any{
			"hard": map[string]string{
				"pods":          "50",
				"limits.cpu":    "8",
				"limits.memory": "8Gi",
			},
		},
	}
	_, _, _ = d.k8sRequest(ctx, http.MethodPost, fmt.Sprintf("%s/api/v1/namespaces/%s/resourcequotas", d.apiServer, ns), quotaManifest, "application/json")

	// 为 Knative 自动注入的 queue-proxy 等未显式声明 limits 的容器补齐默认资源上限，避免触发 ResourceQuota 拒绝创建 Pod
	limitRangeManifest := map[string]any{
		"apiVersion": "v1",
		"kind":       "LimitRange",
		"metadata":   map[string]any{"name": "fndeck-default-limits", "namespace": ns},
		"spec": map[string]any{
			"limits": []map[string]any{
				{
					"type": "Container",
					"default": map[string]string{
						"cpu":    "200m",
						"memory": "128Mi",
					},
					"defaultRequest": map[string]string{
						"cpu":    "25m",
						"memory": "32Mi",
					},
				},
			},
		},
	}
	_, _, _ = d.k8sRequest(ctx, http.MethodPost, fmt.Sprintf("%s/api/v1/namespaces/%s/limitranges", d.apiServer, ns), limitRangeManifest, "application/json")

	// 默认双向隔离策略：
	// - Ingress：仅放行 Knative/网关控制面命名空间进入，彻底阻断跨租户 Namespace 东西向互访；
	// - Egress：放行 CoreDNS（53 端口）及公网出向，默认封禁全部 RFC1918 私网、Link-Local/元数据与 CGNAT 网段，
	//   并支持管理员通过 FNDECK_K3S_EGRESS_ALLOW_CIDRS 显式配置受控内网放行段。
	egressRules := []map[string]any{
		{
			"to": []map[string]any{
				{
					"namespaceSelector": map[string]any{
						"matchLabels": map[string]string{
							"kubernetes.io/metadata.name": "kube-system",
						},
					},
				},
			},
			"ports": []map[string]any{
				{"protocol": "UDP", "port": 53},
				{"protocol": "TCP", "port": 53},
			},
		},
		{
			"to": []map[string]any{
				{
					"ipBlock": map[string]any{
						"cidr": "0.0.0.0/0",
						"except": []string{
							"10.0.0.0/8",
							"172.16.0.0/12",
							"192.168.0.0/16",
							"169.254.0.0/16",
							"100.64.0.0/10",
							"127.0.0.0/8",
						},
					},
				},
			},
		},
	}
	if extraCIDRs := strings.TrimSpace(os.Getenv("FNDECK_K3S_EGRESS_ALLOW_CIDRS")); extraCIDRs != "" {
		for _, cidr := range strings.Split(extraCIDRs, ",") {
			if c := strings.TrimSpace(cidr); c != "" {
				egressRules = append(egressRules, map[string]any{
					"to": []map[string]any{
						{"ipBlock": map[string]any{"cidr": c}},
					},
				})
			}
		}
	}

	netPolManifest := map[string]any{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "NetworkPolicy",
		"metadata":   map[string]any{"name": "fndeck-tenant-isolation", "namespace": ns},
		"spec": map[string]any{
			"podSelector": map[string]any{},
			"policyTypes": []string{"Ingress", "Egress"},
			"ingress": []map[string]any{
				{
					"from": []map[string]any{
						{"namespaceSelector": map[string]any{"matchLabels": map[string]string{"kubernetes.io/metadata.name": "knative-serving"}}},
						{"namespaceSelector": map[string]any{"matchLabels": map[string]string{"kubernetes.io/metadata.name": "kourier-system"}}},
						{"namespaceSelector": map[string]any{"matchLabels": map[string]string{"kubernetes.io/metadata.name": "istio-system"}}},
						{"namespaceSelector": map[string]any{"matchLabels": map[string]string{"kubernetes.io/metadata.name": "kube-system"}}},
						{"namespaceSelector": map[string]any{"matchLabels": map[string]string{"kubernetes.io/metadata.name": "fndeck"}}},
					},
				},
			},
			"egress": egressRules,
		},
	}
	npURL := fmt.Sprintf("%s/apis/networking.k8s.io/v1/namespaces/%s/networkpolicies", d.apiServer, ns)
	code, _, _ := d.k8sRequest(ctx, http.MethodPost, npURL, netPolManifest, "application/json")
	if code == http.StatusConflict {
		_, _, _ = d.k8sRequest(ctx, http.MethodPut, npURL+"/fndeck-tenant-isolation", netPolManifest, "application/json")
	}
	return nil
}

func (d *Driver) k8sRequest(ctx context.Context, method, urlStr string, body any, contentType string) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, urlStr, reader)
	if err != nil {
		return 0, nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if d.token != "" {
		req.Header.Set("Authorization", "Bearer "+d.token)
	}
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return 0, nil, gerror.Wrap(err, "调用 Kubernetes API 失败")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, nil
}

func workspaceNamespace(wsSlug string) string {
	return "fndeck-ws-" + strings.ToLower(strings.TrimSpace(wsSlug))
}

func knativeServiceName(appSlug string) string {
	return "fn-" + strings.ToLower(strings.TrimSpace(appSlug))
}

func resolveCodeRuntimeImage(rt string) string {
	switch rt {
	case consts.RuntimeNode:
		return envOrDefault("FNDECK_RUNTIME_NODE_IMAGE", "ayflying/fndeck-runtime-node:latest")
	case consts.RuntimeBun:
		return envOrDefault("FNDECK_RUNTIME_BUN_IMAGE", "ayflying/fndeck-runtime-bun:latest")
	default:
		return envOrDefault("FNDECK_RUNTIME_PYTHON_IMAGE", "ayflying/fndeck-runtime-python:latest")
	}
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
