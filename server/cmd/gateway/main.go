// Package main 提供零主库依赖的 fndeck 纯边缘入口网关（fndeck-gateway）。
// 启动仅需 Hub 地址与网关凭据（不连 PostgreSQL、不连 Redis），
// 负责承接公网泛域名/自定义域名业务流量、SNI HTTPS、CC 清洗全网联防、静态缓存与 Agent 数据隧道。
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/edgegateway"
	"github.com/ayflying/fndeck/server/internal/selfupdate"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func main() {
	var (
		hubWSURL      string
		gatewayUID    string
		gatewayToken  string
		listenAddr    string
		httpsAddr     string
		publicURL     string
		agentWSURL    string
		peerURL       string
		defaultCert   string
		defaultKey    string
		staticCacheMB int
		maxConns         int
		maxLongConns     int
		maxConnsPerIP    int
		dockerSock       string
		selfUpdateHelper bool
	)

	flag.StringVar(&hubWSURL, "hub", envOr("FNDECK_HUB_WS_URL", ""), "Hub 边缘网关控制入口地址（如 wss://hub.example.com/gateway/connect）")
	flag.StringVar(&gatewayUID, "gateway-id", envOr("FNDECK_GATEWAY_UID", ""), "边缘网关唯一标识（X-Gateway-ID）")
	flag.StringVar(&gatewayToken, "token", envOr("FNDECK_GATEWAY_TOKEN", ""), "边缘网关持久认证令牌（X-Gateway-Token）")
	flag.StringVar(&listenAddr, "listen", envOr("FNDECK_LISTEN_ADDR", ":8000"), "公网 HTTP 监听地址（承载泛域名业务流量与 /agent/connect）")
	flag.StringVar(&httpsAddr, "https-listen", envOr("FNDECK_HTTPS_ADDR", ""), "可选：原生 SNI HTTPS 监听地址（如 :8443）")
	flag.StringVar(&publicURL, "public-url", envOr("FNDECK_PUBLIC_URL", ""), "推荐：网关公网入口地址（如 https://gw1.example.com 或 http://外网IP:18080），自动上报 Hub 并推导 Agent 隧道地址")
	flag.StringVar(&agentWSURL, "agent-ws-url", envOr("FNDECK_AGENT_WS_URL", ""), "可选：显式指定供 Agent 建连的数据隧道 WebSocket 地址（覆盖 FNDECK_PUBLIC_URL 自动推导）")
	flag.StringVar(&peerURL, "peer-url", envOr("FNDECK_PEER_URL", ""), "可选：显式指定跨网关一跳兜底转发地址（默认由 FNDECK_PUBLIC_URL 自动推导）")
	flag.StringVar(&defaultCert, "tls-cert", envOr("FNDECK_TLS_CERT_FILE", ""), "可选：默认泛域名 TLS 证书路径")
	flag.StringVar(&defaultKey, "tls-key", envOr("FNDECK_TLS_KEY_FILE", ""), "可选：默认泛域名 TLS 私钥路径")
	flag.IntVar(&staticCacheMB, "static-cache-mb", envInt("FNDECK_STATIC_CACHE_MB", 128), "静态站点本地内存 LRU 缓存上限（MB）")
	flag.IntVar(&maxConns, "max-conns", envInt("FNDECK_MAX_CONNS", 8192), "单网关全局最大 HTTP 短请求并发上限（过载保护）")
	flag.IntVar(&maxLongConns, "max-long-conns", envInt("FNDECK_MAX_LONG_CONNS", 50000), "单网关全局最大 WebSocket 长连接并发上限")
	flag.IntVar(&maxConnsPerIP, "max-conns-per-ip", envInt("FNDECK_MAX_CONNS_PER_IP", 120), "单 IP HTTP 并发连接上限（WS 长连接自动放宽 8 倍）")
	flag.StringVar(&dockerSock, "docker-sock", envOr("FNDECK_DOCKER_SOCK", "/var/run/docker.sock"), "可选：Docker Socket 路径或 HTTP 地址（挂载后支持控制台一键与自动更新）")
	flag.BoolVar(&selfUpdateHelper, "self-update-helper", false, "内部模式：以短命自更新辅助容器身份执行容器替换")
	flag.Parse()

	if selfUpdateHelper {
		if err := selfupdate.RunDockerHelper(context.Background()); err != nil {
			fmt.Fprintf(os.Stderr, "fndeck 边缘网关自更新辅助进程失败：%v\n", err)
			os.Exit(1)
		}
		return
	}

	if strings.TrimSpace(hubWSURL) == "" || strings.TrimSpace(gatewayUID) == "" || strings.TrimSpace(gatewayToken) == "" {
		fmt.Fprintln(os.Stderr, "错误：必须通过参数或环境变量提供 -hub（FNDECK_HUB_WS_URL）、-gateway-id（FNDECK_GATEWAY_UID）与 -token（FNDECK_GATEWAY_TOKEN）")
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	store := edgegateway.NewStore(defaultCert, defaultKey, staticCacheMB)
	agentHub := tunnel.NewHub()
	hubClient := edgegateway.NewHubClient(hubWSURL, gatewayUID, gatewayToken, store, agentHub)
	hubClient.Advertised = edgegateway.AdvertisedEndpoints{
		PublicURL:  publicURL,
		AgentWSURL: agentWSURL,
		PeerURL:    peerURL,
		ListenAddr: listenAddr,
	}
	reporter := edgegateway.NewReporter(gatewayUID, hubClient)
	srvHandler := edgegateway.NewServer(gatewayUID, store, agentHub, hubClient, reporter)
	srvHandler.SetConnLimits(int64(maxConns), maxConnsPerIP)
	srvHandler.SetLongConnLimit(int64(maxLongConns))

	hubClient.ActiveConns = srvHandler.ActiveConns
	hubClient.ActiveLongConns = srvHandler.ActiveLongConns
	hubClient.QueueStats = reporter.Stats
	hubClient.Updater = selfupdate.NewManager(selfupdate.Options{
		Component:        "gateway",
		UID:              gatewayUID,
		DockerSocket:     dockerSock,
		BinaryPath:       "/app/fndeck-gateway",
		DefaultImage:     "ghcr.io/ayflying/fndeck-gateway:latest",
		DefaultK8sDeploy: "fndeck-gateway",
		PreUpdateDrainFn: func() { store.SetDraining(true) },
	})

	go hubClient.RunForever(ctx)
	go reporter.Run(ctx)

	// 严格收紧 HTTP 头读取超时（防 Slowloris）、请求头字节上限（64KB）与空闲连接回收超时，避免不设上限导致连接耗尽；
	// 不强设短 WriteTimeout 以原生兼容大模型 SSE 流式输出与 WebSocket 长连接。
	httpSrv := &http.Server{
		Addr:              listenAddr,
		Handler:           srvHandler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	var httpsSrv *http.Server
	if strings.TrimSpace(httpsAddr) != "" {
		httpsSrv = &http.Server{
			Addr:              httpsAddr,
			Handler:           srvHandler,
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       60 * time.Second,
			MaxHeaderBytes:    64 << 10,
			TLSConfig: &tls.Config{
				MinVersion:     tls.VersionTLS12,
				GetCertificate: store.GetCertificate,
			},
		}
		go func() {
			fmt.Printf("fndeck 纯边缘网关已开启 SNI HTTPS 监听：%s\n", httpsAddr)
			if err := httpsSrv.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
				fmt.Fprintf(os.Stderr, "HTTPS 服务异常退出：%v\n", err)
			}
		}()
	}

	go func() {
		fmt.Printf("fndeck 纯边缘网关启动成功：version=%s, commit=%s, gateway=%s, listen=%s, public_url=%s, hub=%s\n",
			consts.CurrentVersion(), consts.CurrentBuildCommit(), gatewayUID, listenAddr, publicURL, hubWSURL)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintf(os.Stderr, "HTTP 服务异常退出：%v\n", err)
			stop()
		}
	}()

	<-ctx.Done()
	fmt.Println("fndeck 纯边缘网关正在优雅排空并退出...")
	store.SetDraining(true)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	if httpsSrv != nil {
		_ = httpsSrv.Shutdown(shutdownCtx)
	}
	fmt.Println("fndeck 纯边缘网关已优雅停止")
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	if n, err := strconv.Atoi(raw); err == nil && n > 0 {
		return n
	}
	return fallback
}
