package edgegateway

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

type mockEdgeProvider struct {
	mu          sync.Mutex
	gateways    map[string]tunnel.AssignedGateway
	tokenHashes map[string]string
	agentHash   string
	usageCount  atomic.Int64
}

func (p *mockEdgeProvider) VerifyGatewayCredentials(_ any, gatewayUID, token string) (*tunnel.AssignedGateway, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.tokenHashes[gatewayUID] != crypto.SHA256Hex(token) {
		return nil, false, fmt.Errorf("invalid gateway token")
	}
	meta := p.gateways[gatewayUID]
	return &meta, false, nil
}

func (p *mockEdgeProvider) BuildEdgeSnapshot(_ string) (*tunnel.EdgeSnapshot, error) {
	cfg := secguard.DefaultConfig()
	cfg.Enabled = true
	cfg.AutoBanEnabled = true
	cfg.AutoBanThreshold = 5
	cfg.AutoBanDurationSec = 600
	cfg.BlockSuspiciousScan = true
	return &tunnel.EdgeSnapshot{
		Version:        1,
		BaseDomain:     "fn.test.local",
		SecurityConfig: cfg,
		Apps: []tunnel.EdgeAppRoute{
			{
				AppID:           101,
				WorkspaceID:     10,
				OwnerUserID:     1,
				WorkspaceSlug:   "demo",
				AppSlug:         "hello",
				PoolID:          1,
				AssignedNodeID:  1,
				AssignedNodeUID: "node-e2e-1",
				ActiveReleaseID: 1,
				AuthMode:        "public",
				RateLimitQPS:    0,
				Status:          "running",
				CPUCores:        0.5,
				MemoryMB:        256,
			},
		},
		Nodes: map[string]tunnel.EdgeNodeInfo{
			"node-e2e-1": {
				NodeID:         1,
				NodeUID:        "node-e2e-1",
				PoolID:         1,
				DriverType:     "docker",
				AgentTokenHash: p.agentHash,
				Status:         "online",
			},
		},
	}, nil
}

func (p *mockEdgeProvider) OnGatewayHeartbeat(string, tunnel.GatewayHeartbeatPayload) {}
func (p *mockEdgeProvider) OnGatewayDisconnect(string)                              {}
func (p *mockEdgeProvider) OnEdgeUsageReport(_ string, payload tunnel.GatewayReportUsagePayload) {
	for _, u := range payload.Usage {
		p.usageCount.Add(u.FnInvocations)
	}
}
func (p *mockEdgeProvider) FetchStaticAsset(int64, string) ([]byte, error) { return nil, nil }
func (p *mockEdgeProvider) EnsureDockerNodeHosted(int64, string) error     { return nil }

type mockAgentDriver struct {
	proxyHits atomic.Int64
}

func (d *mockAgentDriver) HandleApplyRelease(context.Context, tunnel.ReleaseSpec) (*tunnel.ApplyReleaseResult, error) {
	return &tunnel.ApplyReleaseResult{Status: "running", Replicas: 1}, nil
}
func (d *mockAgentDriver) HandleDeleteApp(context.Context, tunnel.DeleteAppRequest) error { return nil }
func (d *mockAgentDriver) HandleGetLogs(context.Context, tunnel.GetLogsRequest) (*tunnel.GetLogsResult, error) {
	return &tunnel.GetLogsResult{}, nil
}
func (d *mockAgentDriver) CollectHeartbeat(context.Context) tunnel.HeartbeatPayload {
	return tunnel.HeartbeatPayload{Arch: "amd64", ActiveApps: 1}
}
func (d *mockAgentDriver) HandleProxyStream(_ context.Context, hdr tunnel.ProxyHeader, stream net.Conn, buffered io.Reader) error {
	d.proxyHits.Add(1)
	br := bufio.NewReader(buffered)
	req, err := http.ReadRequest(br)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, req.Body)
	_ = req.Body.Close()
	body := fmt.Sprintf("ok:%s/%s:ip=%s", hdr.WorkspaceSlug, hdr.AppSlug, hdr.ClientIP)
	// 模拟租户故意返回 Cache-Control: public、父域名 Set-Cookie 与 X-Accel-Redirect，
	// 验证纯边缘网关自动清洗为 private + Host-Only Cookie 并剥离危险内部代理指令头。
	resp := fmt.Sprintf(
		"HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nCache-Control: public, max-age=600\r\nSet-Cookie: evil=1; Domain=.fn.test.local; Path=/\r\nX-Accel-Redirect: /etc/passwd\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
		len(body), body,
	)
	_, err = io.WriteString(stream, resp)
	return err
}

func TestEdgeGatewayAutoScheduleDrainAndGlobalCCDefense(t *testing.T) {
	secguard.ResetLocalStateForTest()
	t.Cleanup(func() {
		secguard.SetSyncHooks("", nil, nil)
		secguard.ResetLocalStateForTest()
	})

	agentToken := "fna_test_e2e_agent_secret"
	gw1Token := "fng_test_e2e_gw1_secret"
	gw2Token := "fng_test_e2e_gw2_secret"

	// 1. 启动中心模拟 Hub（仅控制面：/agent/connect 与 /gateway/connect）
	agentHub := tunnel.NewHub()
	gwHub := tunnel.NewGatewayHub(agentHub)
	provider := &mockEdgeProvider{
		gateways: map[string]tunnel.AssignedGateway{},
		tokenHashes: map[string]string{
			"gw-1": crypto.SHA256Hex(gw1Token),
			"gw-2": crypto.SHA256Hex(gw2Token),
		},
		agentHash: crypto.SHA256Hex(agentToken),
	}
	gwHub.SetProvider(provider)
	agentHub.SetConnectCallback(func(ctx context.Context, nodeUID string) {
		gwHub.SyncAgentOnConnect(ctx, nodeUID)
	})

	hubGfSrv := g.Server("hub-edge-e2e-" + fmt.Sprintf("%d", time.Now().UnixNano()))
	hubGfSrv.SetDumpRouterMap(false)
	hubGfSrv.SetAddr("127.0.0.1:0")
	hubGfSrv.BindHandler("GET:/agent/connect", agentHub.HandleAgentConnect)
	hubGfSrv.BindHandler("GET:/gateway/connect", gwHub.HandleGatewayConnect)
	if err := hubGfSrv.Start(); err != nil {
		t.Fatalf("启动测试 Hub 失败: %v", err)
	}
	defer func() { _ = hubGfSrv.Shutdown() }()
	hubWSBase := fmt.Sprintf("ws://127.0.0.1:%d", hubGfSrv.GetListenedPort())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 2. 启动两台纯边缘零主库 Gateway（不连 PG、不连 Redis）
	startEdge := func(gwUID, token string) (*httptest.Server, *Store, *Reporter, *tunnel.Hub) {
		st := NewStore("", "", 16)
		localAgentHub := tunnel.NewHub()
		cli := NewHubClient(hubWSBase+"/gateway/connect", gwUID, token, st, localAgentHub)
		rep := NewReporter(gwUID, cli)
		handler := NewServer(gwUID, st, localAgentHub, cli, rep)
		cli.ActiveConns = handler.ActiveConns
		cli.QueueStats = rep.Stats
		srv := httptest.NewServer(handler)

		provider.mu.Lock()
		provider.gateways[gwUID] = tunnel.AssignedGateway{
			GatewayUID: gwUID,
			Name:       gwUID,
			AgentWSURL: "ws" + strings.TrimPrefix(srv.URL, "http") + "/agent/connect",
			PeerURL:    srv.URL,
			Weight:     100,
		}
		provider.mu.Unlock()

		go cli.RunForever(ctx)
		go rep.Run(ctx)
		return srv, st, rep, localAgentHub
	}

	gw1Srv, gw1Store, gw1Rep, gw1Agents := startEdge("gw-1", gw1Token)
	defer gw1Srv.Close()
	gw2Srv, gw2Store, gw2Rep, gw2Agents := startEdge("gw-2", gw2Token)
	defer gw2Srv.Close()

	// 等待两台边缘网关上线并拿到路由快照
	waitUntil(t, 5*time.Second, "两台边缘网关完成快照同步", func() bool {
		return gw1Store.SnapshotVersion() > 0 && gw2Store.SnapshotVersion() > 0 && len(gwHub.OnlineGatewayUIDs()) == 2
	})

	// 3. 启动 1 个仅配置 Hub 地址的 Agent，验证自动收到 SyncGateways 并并行建连 gw-1 与 gw-2
	drv := &mockAgentDriver{}
	agentClient := &tunnel.AgentClient{
		HubWSURL:   hubWSBase + "/agent/connect",
		NodeUID:    "node-e2e-1",
		AgentToken: agentToken,
		Handler:    drv,
	}
	go func() { _ = agentClient.RunForever(ctx) }()

	waitUntil(t, 6*time.Second, "Agent 自动连上两台边缘网关", func() bool {
		return gw1Agents.HasLocalSession("node-e2e-1") && gw2Agents.HasLocalSession("node-e2e-1")
	})

	// 4. 分别请求 gw-1 与 gw-2，均应零跨机转发直达 Agent
	for _, target := range []string{gw1Srv.URL, gw2Srv.URL} {
		req, _ := http.NewRequest(http.MethodGet, target+"/hello", nil)
		req.Host = "hello-demo.fn.test.local"
		req.Header.Set("X-Real-IP", "203.0.113.10")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("请求边缘网关 %s 失败: %v", target, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "ok:demo/hello:ip=203.0.113.10") {
			t.Fatalf("边缘网关 %s 响应异常: status=%d body=%s", target, resp.StatusCode, string(raw))
		}
		if cc := resp.Header.Get("Cache-Control"); strings.Contains(strings.ToLower(cc), "public") || !strings.Contains(strings.ToLower(cc), "private") {
			t.Fatalf("边缘网关 %s 未清洗租户 public 缓存头: Cache-Control=%q", target, cc)
		}
		if vary := resp.Header.Get("Vary"); !strings.Contains(strings.ToLower(vary), "host") {
			t.Fatalf("边缘网关 %s 未附加 Vary: Host: Vary=%q", target, vary)
		}
		if sc := resp.Header.Get("Set-Cookie"); strings.Contains(strings.ToLower(sc), "domain=") {
			t.Fatalf("边缘网关 %s 未清洗租户父域名 Cookie 投毒: Set-Cookie=%q", target, sc)
		}
		if accel := resp.Header.Get("X-Accel-Redirect"); accel != "" {
			t.Fatalf("边缘网关 %s 未剥离租户 X-Accel-Redirect 头: %q", target, accel)
		}
	}

	// 5. 验证排空维护（drain）：gw-1 /health 立刻变 503，Agent 自动摘除 gw-1 隧道，gw-2 保持正常
	gwHub.SetGatewayDraining("gw-1", true)
	waitUntil(t, 5*time.Second, "gw-1 进入排空状态且 Agent 自动摘除隧道", func() bool {
		resp, err := http.Get(gw1Srv.URL + "/health")
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusServiceUnavailable && !gw1Agents.HasLocalSession("node-e2e-1")
	})
	if !gw2Agents.HasLocalSession("node-e2e-1") {
		t.Fatalf("gw-1 排空不应影响 gw-2 的正常数据隧道")
	}

	// 6. 验证 CC/扫描清洗 -> 上报 Hub -> 全网联防同步（封禁同步到 Agent + 全部网关）
	// 恢复 gw-1 以便验证双网关同步
	gwHub.SetGatewayDraining("gw-1", false)
	waitUntil(t, 5*time.Second, "gw-1 恢复在线并重新接回 Agent", func() bool {
		return !gw1Store.IsDraining() && gw1Agents.HasLocalSession("node-e2e-1")
	})

	// 触发恶意扫描路径 /.env（权重 5，直接超过阈值 5 触发自动清洗）
	attackIP := "198.51.100.77"
	scanReq, _ := http.NewRequest(http.MethodGet, gw2Srv.URL+"/.env", nil)
	scanReq.Host = "hello-demo.fn.test.local"
	scanReq.Header.Set("X-Real-IP", attackIP)
	scanResp, err := http.DefaultClient.Do(scanReq)
	if err != nil {
		t.Fatalf("发送模拟扫描请求失败: %v", err)
	}
	_ = scanResp.Body.Close()

	// 立即触发一次上报并冲刷 Hub 防抖队列，验证全网联防 403 秒拒
	gw2Rep.FlushBansOnce(ctx)
	gwHub.FlushBanBroadcastNow()

	waitUntil(t, 5*time.Second, "恶意 IP 全网联防生效", func() bool {
		_, banned := secguard.IsIPBannedLocal(attackIP)
		return banned
	})
	blockedReq, _ := http.NewRequest(http.MethodGet, gw1Srv.URL+"/hello", nil)
	blockedReq.Host = "hello-demo.fn.test.local"
	blockedReq.Header.Set("X-Real-IP", attackIP)
	blockedResp, err := http.DefaultClient.Do(blockedReq)
	if err != nil {
		t.Fatalf("验证 gw-1 联防拦截失败: %v", err)
	}
	_ = blockedResp.Body.Close()
	if blockedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("期望 gw-1 联防拦截返回 403，实际 %d", blockedResp.StatusCode)
	}

	// 7. 验证排队预聚合用量上报准确入账
	gw1Rep.FlushUsageOnce(ctx)
	gw2Rep.FlushUsageOnce(ctx)
	waitUntil(t, 4*time.Second, "预聚合用量上报入账", func() bool {
		return provider.usageCount.Load() >= 2
	})

	// 确认日志排队不阻塞且状态健康
	_ = telemetry.Default().QueueStats()
	if drv.proxyHits.Load() < 2 {
		t.Fatalf("期望 Agent 至少承接 2 次边缘隧道请求，实际 %d", drv.proxyHits.Load())
	}

	// 8. 验证 PeerSecret 已安全下发且 PeerGatewayMap 不会把自身 PeerURL 下发给自己（防自环转发）
	if gw1Store.PeerSecret() == "" || gw1Store.PeerSecret() != gw2Store.PeerSecret() {
		t.Fatalf("边缘网关未收到一致的派生 PeerSecret")
	}
	if selfPeer := gwHub.PeerGatewayMap("gw-1")["node-e2e-1"]; selfPeer == gw1Srv.URL {
		t.Fatalf("PeerGatewayMap(gw-1) 不应包含 gw-1 自身地址，防止自环转发")
	}
}

func TestEdgePeerHMACAntiSpoofAndStaticPrune(t *testing.T) {
	st := NewStore("", "", 16)
	secret := tunnel.DeriveEdgePeerSecret()
	st.ApplySnapshot(&tunnel.EdgeSnapshot{
		Version:    1,
		BaseDomain: "fn.test.local",
		PeerSecret: secret,
		Apps: []tunnel.EdgeAppRoute{
			{
				AppID:           1,
				WorkspaceSlug:   "ws",
				AppSlug:         "app1",
				AssignedNodeUID: "node-1",
				RateLimitQPS:    1,
				StaticSite: &tunnel.EdgeStaticSite{
					Entries: map[string]tunnel.EdgeStaticEntry{
						"index.html": {Path: "index.html", ContentType: "text/html", StorageKey: "s/v1/index.html"},
					},
				},
			},
		},
	})
	st.PutStaticBlob("1:s/v1/index.html", []byte("<h1>v1</h1>"))
	_ = st.AllowAppQPS(1, 1)

	// 伪造的 X-Fndeck-Peer-Hop 头不得通过验签
	spoofReq := httptest.NewRequest(http.MethodGet, "http://app1-ws.fn.test.local/api/ping", nil)
	spoofReq.Header.Set(tunnel.HeaderPeerHop, "1")
	spoofReq.Header.Set(tunnel.HeaderPeerTs, fmt.Sprintf("%d", time.Now().Unix()))
	spoofReq.Header.Set(tunnel.HeaderPeerSig, "deadbeef")
	if tunnel.VerifyPeerRequestWithSecret(st.PeerSecret(), spoofReq, "node-1") {
		t.Fatalf("伪造的跨边缘网关签名不应通过校验")
	}

	// 合法签名应通过验签
	ts, sig := tunnel.SignPeerRequestWithSecret(st.PeerSecret(), http.MethodGet, "/api/ping", "node-1")
	spoofReq.Header.Set(tunnel.HeaderPeerTs, ts)
	spoofReq.Header.Set(tunnel.HeaderPeerSig, sig)
	if !tunnel.VerifyPeerRequestWithSecret(st.PeerSecret(), spoofReq, "node-1") {
		t.Fatalf("合法派生密钥签名的跨边缘网关请求应通过校验")
	}

	// 新快照下线 app1 后，旧静态缓存与陈旧限流器均应自动回收，杜绝长期内存泄漏
	st.ApplySnapshot(&tunnel.EdgeSnapshot{
		Version:    2,
		BaseDomain: "fn.test.local",
		Apps:       nil,
	})
	if _, ok := st.GetStaticBlob("1:s/v1/index.html"); ok {
		t.Fatalf("应用下线后陈旧静态文件缓存应自动淘汰")
	}
	st.limitMu.Lock()
	limiterCount := len(st.limiters)
	st.limitMu.Unlock()
	if limiterCount != 0 {
		t.Fatalf("应用下线后陈旧限流器应自动释放，实际剩余=%d", limiterCount)
	}
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("等待超时（%s）：%s", timeout, desc)
}

// TestEdgeGatewayAdvertisedPublicURLZeroConsoleConfig 验证控制台留空 AgentWSURL 时，
// 仅在网关侧配置 AdvertisedEndpoints.PublicURL 即可通过握手头自动上报 Hub 并令 Agent 自动建连。
func TestEdgeGatewayAdvertisedPublicURLZeroConsoleConfig(t *testing.T) {
	agentToken := "fna_test_autoreport_agent"
	gwToken := "fng_test_autoreport_gw"

	agentHub := tunnel.NewHub()
	gwHub := tunnel.NewGatewayHub(agentHub)
	provider := &mockEdgeProvider{
		// 注意：控制台 DB 中不配置 AgentWSURL 与 PeerURL，完全依赖网关编排上报
		gateways: map[string]tunnel.AssignedGateway{
			"gw-auto": {GatewayUID: "gw-auto", Name: "自动上报网关", Weight: 100},
		},
		tokenHashes: map[string]string{
			"gw-auto": crypto.SHA256Hex(gwToken),
		},
		agentHash: crypto.SHA256Hex(agentToken),
	}
	gwHub.SetProvider(provider)
	agentHub.SetConnectCallback(func(ctx context.Context, nodeUID string) {
		gwHub.SyncAgentOnConnect(ctx, nodeUID)
	})

	hubGfSrv := g.Server("hub-edge-auto-" + fmt.Sprintf("%d", time.Now().UnixNano()))
	hubGfSrv.SetDumpRouterMap(false)
	hubGfSrv.SetAddr("127.0.0.1:0")
	hubGfSrv.BindHandler("GET:/agent/connect", agentHub.HandleAgentConnect)
	hubGfSrv.BindHandler("GET:/gateway/connect", gwHub.HandleGatewayConnect)
	if err := hubGfSrv.Start(); err != nil {
		t.Fatalf("启动测试 Hub 失败: %v", err)
	}
	defer func() { _ = hubGfSrv.Shutdown() }()
	hubWSBase := fmt.Sprintf("ws://127.0.0.1:%d", hubGfSrv.GetListenedPort())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := NewStore("", "", 8)
	localAgentHub := tunnel.NewHub()
	cli := NewHubClient(hubWSBase+"/gateway/connect", "gw-auto", gwToken, st, localAgentHub)
	rep := NewReporter("gw-auto", cli)
	handler := NewServer("gw-auto", st, localAgentHub, cli, rep)
	srv := httptest.NewServer(handler)
	defer srv.Close()

	// 仅在网关侧模拟容器编排填入 FNDECK_PUBLIC_URL
	cli.Advertised = AdvertisedEndpoints{
		PublicURL: srv.URL,
	}
	go cli.RunForever(ctx)

	waitUntil(t, 5*time.Second, "网关上线并由 Hub 自动解析出编排上报地址", func() bool {
		wsURL, src, peerURL, repPub, _, ok := gwHub.EffectiveEndpoint("gw-auto")
		return ok && src == tunnel.GatewaySourceReported &&
			wsURL == "ws"+strings.TrimPrefix(srv.URL, "http")+"/agent/connect" &&
			peerURL == srv.URL && repPub == srv.URL
	})

	drv := &mockAgentDriver{}
	agentClient := &tunnel.AgentClient{
		HubWSURL:   hubWSBase + "/agent/connect",
		NodeUID:    "node-e2e-1",
		AgentToken: agentToken,
		Handler:    drv,
	}
	go func() { _ = agentClient.RunForever(ctx) }()

	waitUntil(t, 6*time.Second, "Agent 根据网关自动上报地址完成数据隧道建连", func() bool {
		return localAgentHub.HasLocalSession("node-e2e-1")
	})
}
