package selfupdate

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
)

const (
	k8sSATokenPath     = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	k8sSACAPath        = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
	k8sSANamespacePath = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"
)

type k8sContext struct {
	apiServer  string
	token      string
	namespace  string
	deployment string
	httpClient *http.Client
}

func resolveK8sContext(opts Options) (*k8sContext, bool) {
	token := strings.TrimSpace(opts.KubeBearerToken)
	if token == "" {
		raw, err := os.ReadFile(k8sSATokenPath)
		if err != nil {
			return nil, false
		}
		token = strings.TrimSpace(string(raw))
	}
	if token == "" {
		return nil, false
	}
	apiServer := strings.TrimRight(strings.TrimSpace(opts.KubeAPIServer), "/")
	if apiServer == "" {
		host := strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_HOST"))
		port := strings.TrimSpace(os.Getenv("KUBERNETES_SERVICE_PORT"))
		if host == "" || port == "" {
			return nil, false
		}
		apiServer = fmt.Sprintf("https://%s:%s", host, port)
	}
	ns := strings.TrimSpace(os.Getenv("FNDECK_K8S_NAMESPACE"))
	if ns == "" {
		if raw, err := os.ReadFile(k8sSANamespacePath); err == nil {
			ns = strings.TrimSpace(string(raw))
		}
	}
	if ns == "" {
		ns = "fndeck-system"
	}
	deploy := strings.TrimSpace(os.Getenv("FNDECK_K8S_DEPLOYMENT"))
	if deploy == "" {
		deploy = strings.TrimSpace(opts.DefaultK8sDeploy)
	}
	if deploy == "" {
		deploy = "fndeck-" + strings.TrimSpace(opts.Component)
	}

	tlsCfg := &tls.Config{InsecureSkipVerify: opts.KubeInsecureTLS}
	if caBytes, err := os.ReadFile(k8sSACAPath); err == nil {
		pool := x509.NewCertPool()
		if pool.AppendCertsFromPEM(caBytes) {
			tlsCfg.RootCAs = pool
		}
	}
	return &k8sContext{
		apiServer:  apiServer,
		token:      token,
		namespace:  ns,
		deployment: deploy,
		httpClient: &http.Client{
			Timeout:   15 * time.Second,
			Transport: &http.Transport{TLSClientConfig: tlsCfg},
		},
	}, true
}

func (k *k8sContext) doReq(ctx context.Context, method, endpoint string, body any, contentType string) (int, []byte, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, r)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+k.token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := k.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	return resp.StatusCode, raw, err
}

func detectK8sCapability(ctx context.Context, opts Options) (Capability, bool) {
	kc, ok := resolveK8sContext(opts)
	if !ok {
		return Capability{}, false
	}
	pCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	endpoint := fmt.Sprintf("%s/apis/apps/v1/namespaces/%s/deployments/%s", kc.apiServer, kc.namespace, kc.deployment)
	code, raw, err := kc.doReq(pCtx, http.MethodGet, endpoint, nil, "")
	if err != nil || code != http.StatusOK {
		return Capability{}, false
	}
	runningImage := ""
	var dep struct {
		Spec struct {
			Template struct {
				Spec struct {
					Containers []struct {
						Name  string `json:"name"`
						Image string `json:"image"`
					} `json:"containers"`
				} `json:"spec"`
			} `json:"template"`
		} `json:"spec"`
	}
	if json.Unmarshal(raw, &dep) == nil && len(dep.Spec.Template.Spec.Containers) > 0 {
		runningImage = strings.TrimSpace(dep.Spec.Template.Spec.Containers[0].Image)
	}
	return Capability{
		Capable:      true,
		Method:       MethodK8s,
		RunningImage: runningImage,
	}, true
}

func triggerK8sSelfUpdate(ctx context.Context, opts Options, capInfo Capability, req Request) (*Result, error) {
	kc, ok := resolveK8sContext(opts)
	if !ok {
		return nil, gerror.New("无法解析 K8s 集群内配置")
	}
	endpoint := fmt.Sprintf("%s/apis/apps/v1/namespaces/%s/deployments/%s", kc.apiServer, kc.namespace, kc.deployment)
	code, raw, err := kc.doReq(ctx, http.MethodGet, endpoint, nil, "")
	if err != nil || code != http.StatusOK {
		return nil, gerror.Newf("读取 K8s Deployment %s/%s 失败（HTTP %d，请确认 ClusterRole 已授予 apps/deployments 权限）", kc.namespace, kc.deployment, code)
	}
	var dep struct {
		Spec struct {
			Template struct {
				Spec struct {
					Containers []struct {
						Name  string `json:"name"`
						Image string `json:"image"`
					} `json:"containers"`
				} `json:"spec"`
			} `json:"template"`
		} `json:"spec"`
	}
	if err = json.Unmarshal(raw, &dep); err != nil || len(dep.Spec.Template.Spec.Containers) == 0 {
		return nil, gerror.New("解析 K8s Deployment 容器清单失败")
	}
	containerName := dep.Spec.Template.Spec.Containers[0].Name
	oldImage := strings.TrimSpace(dep.Spec.Template.Spec.Containers[0].Image)
	targetImage := ResolveTargetImage(oldImage, req.TargetImage, req.TargetVersion, opts.DefaultImage)

	patchBody := map[string]any{
		"spec": map[string]any{
			"template": map[string]any{
				"metadata": map[string]any{
					"annotations": map[string]string{
						"fndeck.io/restarted-at": time.Now().UTC().Format(time.RFC3339),
					},
				},
				"spec": map[string]any{
					"containers": []map[string]any{
						{
							"name":            containerName,
							"image":           targetImage,
							"imagePullPolicy": "Always",
						},
					},
				},
			},
		},
	}
	pCode, pRaw, pErr := kc.doReq(ctx, http.MethodPatch, endpoint, patchBody, "application/strategic-merge-patch+json")
	if pErr != nil || pCode < 200 || pCode >= 300 {
		return nil, gerror.Newf("触发 K8s Deployment 滚动升级失败（HTTP %d）: %v %s", pCode, pErr, strings.TrimSpace(string(pRaw)))
	}
	return &Result{
		Status:      StatusUpdating,
		Method:      MethodK8s,
		Message:     fmt.Sprintf("已向 K8s Deployment %s/%s 下发滚动更新（镜像 %s）", kc.namespace, kc.deployment, targetImage),
		OldImage:    oldImage,
		TargetImage: targetImage,
	}, nil
}
