// Package main 提供轻量跨架构 fndeck Agent 入口二进制。
// 同一可执行文件通过 -driver 参数支持 docker（纯 Docker/NAS）与 k3s-knative（K3s 弹性集群）双驱动。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ayflying/fndeck/server/internal/agentdata"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/driver"
	dockerDriver "github.com/ayflying/fndeck/server/internal/driver/docker"
	knativeDriver "github.com/ayflying/fndeck/server/internal/driver/knative"
	"github.com/ayflying/fndeck/server/internal/hostmetrics"
	"github.com/ayflying/fndeck/server/internal/selfupdate"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func main() {
	var (
		hubWSURL         string
		nodeUID          string
		agentToken       string
		driverType       string
		dockerSock       string
		workDir          string
		kubeAPI          string
		kubeToken        string
		kourierAddr      string
		kubeInsec        bool
		selfUpdateHelper bool
		dataProxyAddr    string
		dataProxyURL     string
		pgProxyAddr      string
		redisProxyAddr   string
		dataProxyHost    string
	)

	flag.StringVar(&hubWSURL, "hub", os.Getenv("FNDECK_HUB_WS_URL"), "Hub WebSocket 隧道地址（如 wss://fn.example.com/agent/connect）")
	// 规范环境变量为 FNDECK_NODE_UID，同时兼容旧版控制台生成的 FNDECK_AGENT_ID
	flag.StringVar(&nodeUID, "node-id", firstEnv("FNDECK_NODE_UID", "FNDECK_AGENT_ID"), "节点唯一标识（X-Agent-ID）")
	flag.StringVar(&agentToken, "token", os.Getenv("FNDECK_AGENT_TOKEN"), "节点持久认证令牌（X-Agent-Token）")
	flag.StringVar(&driverType, "driver", envOr("FNDECK_DRIVER", consts.DriverDocker), "驱动类型：docker 或 k3s-knative")
	flag.StringVar(&dockerSock, "docker-sock", envOr("FNDECK_DOCKER_SOCK", "/var/run/docker.sock"), "Docker Socket 路径或 HTTP 地址")
	flag.StringVar(&workDir, "work-dir", envOr("FNDECK_WORK_DIR", "/var/lib/fndeck"), "Agent 本地代码包与依赖缓存目录")
	flag.StringVar(&kubeAPI, "kube-api", os.Getenv("FNDECK_KUBE_API"), "可选：Kubernetes API Server 地址（集群内自动发现）")
	flag.StringVar(&kubeToken, "kube-token", os.Getenv("FNDECK_KUBE_TOKEN"), "可选：Kubernetes Bearer Token")
	flag.StringVar(&kourierAddr, "kourier-addr", envOr("FNDECK_KOURIER_ADDR", "kourier-internal.kourier-system.svc.cluster.local:80"), "K3s 集群内 Knative 内部入口地址")
	flag.BoolVar(&kubeInsec, "kube-insecure", false, "是否跳过 K8s API TLS 证书校验（仅测试用）")
	flag.BoolVar(&selfUpdateHelper, "self-update-helper", false, "内部模式：以短命自更新辅助容器身份执行容器替换")
	flag.StringVar(&dataProxyAddr, "data-proxy-addr", envOr("FNDECK_DATA_PROXY_ADDR", agentdata.DefaultListenAddr), "Agent 本地 HTTP 就近数据代理监听地址（默认 :18081，设为 off 关闭）")
	flag.StringVar(&dataProxyURL, "data-proxy-url", os.Getenv("FNDECK_DATA_PROXY_URL"), "可选：Agent 本地 HTTP 数据代理对外宣告地址（不含 /data/v1，如 http://10.7.0.10:18081）")
	flag.StringVar(&pgProxyAddr, "pg-proxy-addr", envOr("FNDECK_PG_PROXY_ADDR", agentdata.DefaultPGProxyListenAddr), "Agent 本地 PG 原生线协议代理监听地址（默认 :15432，设为 off 关闭）")
	flag.StringVar(&redisProxyAddr, "redis-proxy-addr", envOr("FNDECK_REDIS_PROXY_ADDR", agentdata.DefaultRedisProxyListenAddr), "Agent 本地 Redis 原生 RESP 协议代理监听地址（默认 :16379，设为 off 关闭）")
	flag.StringVar(&dataProxyHost, "data-proxy-host", os.Getenv("FNDECK_DATA_PROXY_HOST"), "可选：Agent 本地 PG/Redis 线协议代理对外宣告主机 IP/域名")
	flag.Parse()

	if selfUpdateHelper {
		if err := selfupdate.RunDockerHelper(context.Background()); err != nil {
			fmt.Fprintf(os.Stderr, "fndeck Agent 自更新辅助进程失败：%v\n", err)
			os.Exit(1)
		}
		return
	}

	if strings.TrimSpace(hubWSURL) == "" || strings.TrimSpace(nodeUID) == "" || strings.TrimSpace(agentToken) == "" {
		fmt.Fprintln(os.Stderr, "错误：必须通过参数或环境变量提供 -hub、-node-id 与 -token")
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var (
		drv driver.RuntimeDriver
		err error
	)
	switch driverType {
	case consts.DriverDocker:
		drv = dockerDriver.New(dockerDriver.Config{
			NodeUID:    nodeUID,
			SocketPath: dockerSock,
			WorkDir:    workDir,
			HubWSURL:   hubWSURL,
		})
	case consts.DriverK3sKnative:
		drv, err = knativeDriver.New(knativeDriver.Config{
			NodeUID:     nodeUID,
			APIServer:   kubeAPI,
			BearerToken: kubeToken,
			InsecureTLS: kubeInsec,
			KourierAddr: kourierAddr,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "错误：初始化 K3s-Knative 驱动失败：%v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "错误：不支持的驱动类型 %q（仅支持 docker 或 k3s-knative）\n", driverType)
		os.Exit(1)
	}

	if err = drv.Start(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "错误：启动驱动失败：%v\n", err)
		os.Exit(1)
	}
	defer func() {
		_ = drv.Stop(context.Background())
	}()

	updater := selfupdate.NewManager(selfupdate.Options{
		Component:        "agent",
		UID:              nodeUID,
		DockerSocket:     dockerSock,
		BinaryPath:       "/app/fndeck-agent",
		DefaultImage:     "ayflying/fndeck-agent:latest",
		DefaultK8sDeploy: "fndeck-agent",
		KubeAPIServer:    kubeAPI,
		KubeBearerToken:  kubeToken,
		KubeInsecureTLS:  kubeInsec,
	})

	dataProxy := agentdata.New(agentdata.Config{
		ListenAddr:      dataProxyAddr,
		AdvertiseURL:    dataProxyURL,
		PGListenAddr:    pgProxyAddr,
		RedisListenAddr: redisProxyAddr,
		AdvertiseHost:   dataProxyHost,
		FallbackHub:     agentdata.DeriveHubHTTPBaseURL(hubWSURL),
	})
	if dpErr := dataProxy.Start(ctx); dpErr != nil {
		fmt.Fprintf(os.Stderr, "警告：启动 Agent 本地数据代理失败，将回退由 Hub 代理数据面：%v\n", dpErr)
	} else if dataProxy.Port() > 0 || dataProxy.PGProxyPort() > 0 || dataProxy.RedisProxyPort() > 0 {
		fmt.Printf("fndeck Agent 就近数据代理已启动：http=%d, pg=%d, redis=%d\n",
			dataProxy.Port(), dataProxy.PGProxyPort(), dataProxy.RedisProxyPort())
		defer func() {
			_ = dataProxy.Stop(context.Background())
		}()
	}

	fmt.Printf("fndeck Agent 启动成功：version=%s, commit=%s, node=%s, driver=%s, hub=%s\n",
		consts.CurrentVersion(), consts.CurrentBuildCommit(), nodeUID, driverType, hubWSURL)
	client := &tunnel.AgentClient{
		HubWSURL:   hubWSURL,
		NodeUID:    nodeUID,
		AgentToken: agentToken,
		OnHubConnected: func(activeWSURL string) {
			if setter, ok := drv.(interface{ SetActiveHubWSURL(string) }); ok {
				setter.SetActiveHubWSURL(activeWSURL)
			}
		},
		Handler: &monitoredDriver{
			ControlHandler: drv,
			sampler:        hostmetrics.New(),
			updater:        updater,
			dataProxy:      dataProxy,
		},
	}
	if err = client.RunForever(ctx); err != nil && ctx.Err() == nil {
		fmt.Fprintf(os.Stderr, "Agent 异常退出：%v\n", err)
		os.Exit(1)
	}
	fmt.Println("fndeck Agent 已优雅停止")
}

// 在 Agent 入口统一补充主机指标与远程自更新能力，不改变驱动原有的副本、架构及扩展信息。
type monitoredDriver struct {
	tunnel.ControlHandler
	sampler   *hostmetrics.Sampler
	updater   *selfupdate.Manager
	dataProxy *agentdata.Server

	capMu    sync.Mutex
	capCache selfupdate.Capability
	capAt    time.Time
}

func (d *monitoredDriver) HandleSyncDataProxy(ctx context.Context, snap tunnel.DataProxySnapshot) error {
	if d.dataProxy == nil {
		return nil
	}
	return d.dataProxy.HandleSyncDataProxy(ctx, snap)
}

func (d *monitoredDriver) CollectDataProxyHeartbeat() tunnel.DataProxyHeartbeatInfo {
	if d.dataProxy == nil {
		return tunnel.DataProxyHeartbeatInfo{}
	}
	return d.dataProxy.CollectDataProxyHeartbeat()
}

func (d *monitoredDriver) RestoreDataUsageDeltas(deltas []tunnel.DataUsageDelta) {
	if d.dataProxy == nil {
		return
	}
	d.dataProxy.RestoreDataUsageDeltas(deltas)
}

func (d *monitoredDriver) CollectSelfUpdateCapability(ctx context.Context) selfupdate.Capability {
	if d.updater == nil {
		return selfupdate.Capability{Method: selfupdate.MethodNone}
	}
	d.capMu.Lock()
	if !d.capAt.IsZero() && time.Since(d.capAt) < 60*time.Second {
		cached := d.capCache
		d.capMu.Unlock()
		return cached
	}
	d.capMu.Unlock()

	detectCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	capInfo := d.updater.DetectCapability(detectCtx)
	cancel()

	d.capMu.Lock()
	d.capCache = capInfo
	d.capAt = time.Now()
	d.capMu.Unlock()
	return capInfo
}

func (d *monitoredDriver) HandleSelfUpdate(ctx context.Context, req tunnel.SelfUpdateRequest) (*tunnel.SelfUpdateResult, error) {
	if d.updater == nil {
		return &tunnel.SelfUpdateResult{
			Status:  selfupdate.StatusUnsupported,
			Method:  selfupdate.MethodNone,
			Message: "Agent 未初始化自更新管理器",
		}, nil
	}
	return d.updater.Trigger(ctx, req)
}

func (d *monitoredDriver) CollectHeartbeat(ctx context.Context) tunnel.HeartbeatPayload {
	hb := d.ControlHandler.CollectHeartbeat(ctx)
	metrics := d.sampler.Sample()
	if len(metrics) != 0 {
		for key, value := range hb.Metrics {
			metrics[key] = value
		}
		hb.Metrics = metrics
	}
	hb.HostIPs = hostmetrics.CollectHostIPs()
	return hb
}

// 透传托管数据容器控制能力，使 Docker 驱动的算力节点可直接承接 PG / Redis 容器自动部署与参数变更。
func (d *monitoredDriver) HandleDataContainerUp(ctx context.Context, spec tunnel.DataContainerSpec) (*tunnel.DataContainerUpResult, error) {
	dh, ok := d.ControlHandler.(tunnel.DataContainerHandler)
	if !ok {
		return nil, fmt.Errorf("当前算力节点驱动暂不支持托管数据容器")
	}
	return dh.HandleDataContainerUp(ctx, spec)
}

func (d *monitoredDriver) HandleDataContainerRemove(ctx context.Context, req tunnel.DataContainerRemoveRequest) error {
	dh, ok := d.ControlHandler.(tunnel.DataContainerHandler)
	if !ok {
		return fmt.Errorf("当前算力节点驱动暂不支持移除托管数据容器")
	}
	return dh.HandleDataContainerRemove(ctx, req)
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}
