package tunnel

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/ayflying/fndeck/server/internal/service/secguard"
)

func TestControlStreamGzipRoundTripAndLegacyFallback(t *testing.T) {
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()

	srvSess, err := yamux.Server(c1, NewYamuxConfig())
	if err != nil {
		t.Fatalf("创建 yamux Server 失败: %v", err)
	}
	defer srvSess.Close()

	cliSess, err := yamux.Client(c2, NewYamuxConfig())
	if err != nil {
		t.Fatalf("创建 yamux Client 失败: %v", err)
	}
	defer cliSess.Close()

	largeText := strings.Repeat("fndeck-edge-snapshot-routing-entry-", 120) // >4KB 高度可压缩文本
	go func() {
		for {
			st, aErr := srvSess.AcceptStream()
			if aErr != nil {
				return
			}
			go func(s *yamux.Stream) {
				defer s.Close()
				env, rErr := ReadControlEnvelope(s)
				if rErr != nil {
					return
				}
				allowGzip := env.Command == "echo_gzip"
				resp := ControlEnvelope{
					ReqID:   env.ReqID,
					Command: env.Command,
					Payload: env.Payload,
				}
				_ = WriteControlResponseEnvelope(s, resp, allowGzip)
			}(st)
		}
	}()

	before := SnapshotControlTrafficStats()
	type echoMsg struct {
		Body string `json:"body"`
	}
	var outGzip echoMsg
	if err = CallControlStreamWithOptions(context.Background(), cliSess, 5*time.Second, "echo_gzip", echoMsg{Body: largeText}, &outGzip, true); err != nil {
		t.Fatalf("gzip 控制流双向往返失败: %v", err)
	}
	if outGzip.Body != largeText {
		t.Fatalf("gzip 解压内容不一致，长度 got=%d want=%d", len(outGzip.Body), len(largeText))
	}
	afterGzip := SnapshotControlTrafficStats()
	if afterGzip.CompressedCalls <= before.CompressedCalls {
		t.Fatalf("大载荷应命中 gzip 压缩，before=%d after=%d", before.CompressedCalls, afterGzip.CompressedCalls)
	}
	wireDelta := afterGzip.TxBytes - before.TxBytes
	rawDelta := afterGzip.RawTxBytes - before.RawTxBytes
	if wireDelta >= rawDelta/2 {
		t.Fatalf("期望 gzip 将高度重复 JSON 压到 50%% 以下，实际 wire=%d raw=%d", wireDelta, rawDelta)
	}

	// 验证旧版明文模式仍 100% 兼容
	var outPlain echoMsg
	if err = CallControlStreamWithOptions(context.Background(), cliSess, 5*time.Second, "echo_plain", echoMsg{Body: largeText}, &outPlain, false); err != nil {
		t.Fatalf("明文兼容控制流失败: %v", err)
	}
	if outPlain.Body != largeText {
		t.Fatalf("明文回执不一致")
	}
}

type stubSnapProvider struct {
	ver  atomic.Int64
	apps atomic.Int32
}

func (p *stubSnapProvider) VerifyGatewayCredentials(any, string, string) (*AssignedGateway, bool, error) {
	return nil, false, nil
}
func (p *stubSnapProvider) OnGatewayHeartbeat(string, GatewayHeartbeatPayload)  {}
func (p *stubSnapProvider) OnGatewayDisconnect(string)                          {}
func (p *stubSnapProvider) OnEdgeUsageReport(string, GatewayReportUsagePayload) {}
func (p *stubSnapProvider) FetchStaticAsset(int64, string) ([]byte, error)      { return nil, nil }
func (p *stubSnapProvider) EnsureDockerNodeHosted(int64, string) error          { return nil }
func (p *stubSnapProvider) BuildEdgeSnapshot(string) (*EdgeSnapshot, error) {
	cnt := int(p.apps.Load())
	apps := make([]EdgeAppRoute, 0, cnt)
	for i := 0; i < cnt; i++ {
		apps = append(apps, EdgeAppRoute{
			AppID:         int64(i + 1),
			WorkspaceSlug: "ws",
			AppSlug:       "app",
			Status:        "running",
		})
	}
	return &EdgeSnapshot{
		Version:        p.ver.Add(1),
		BaseDomain:     "fn.example.com",
		SecurityConfig: secguard.SecurityConfig{Enabled: true},
		Apps:           apps,
	}, nil
}

func TestEdgeSnapshotHashDedupSkipsUnchangedPush(t *testing.T) {
	s1 := &EdgeSnapshot{Version: 1, BaseDomain: "fn.example.com", Apps: []EdgeAppRoute{{AppID: 1, AppSlug: "a"}}}
	s2 := &EdgeSnapshot{Version: 99, BaseDomain: "fn.example.com", Apps: []EdgeAppRoute{{AppID: 1, AppSlug: "a"}}}
	s3 := &EdgeSnapshot{Version: 100, BaseDomain: "fn.example.com", Apps: []EdgeAppRoute{{AppID: 1, AppSlug: "b"}}}
	if ComputeEdgeSnapshotHash(s1) != ComputeEdgeSnapshotHash(s2) {
		t.Fatalf("仅 Version 递增不应改变快照内容哈希")
	}
	if ComputeEdgeSnapshotHash(s1) == ComputeEdgeSnapshotHash(s3) {
		t.Fatalf("内容变化后快照哈希必须不同")
	}

	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	gwSide, _ := yamux.Server(c1, NewYamuxConfig())
	hubSide, _ := yamux.Client(c2, NewYamuxConfig())
	defer gwSide.Close()
	defer hubSide.Close()

	var received atomic.Int32
	go func() {
		for {
			st, err := gwSide.AcceptStream()
			if err != nil {
				return
			}
			go func(s *yamux.Stream) {
				defer s.Close()
				env, rErr := ReadControlEnvelope(s)
				if rErr != nil {
					return
				}
				if env.Command == GwCmdSyncSnapshot {
					received.Add(1)
				}
				_ = WriteControlResponseEnvelope(s, ControlEnvelope{ReqID: env.ReqID, Command: env.Command}, true)
			}(st)
		}
	}()

	prov := &stubSnapProvider{}
	prov.apps.Store(1)
	gh := NewGatewayHub(NewHub())
	gh.SetProvider(prov)
	gs := &gatewaySession{
		gatewayUID:   "gw-dedup",
		session:      hubSide,
		supportsGzip: true,
		nodeUIDs:     make(map[string]struct{}),
		closed:       make(chan struct{}),
	}

	beforeSkip := SnapshotControlTrafficStats().SkippedSnapshots
	gh.pushSnapshotToGateway(gs, true)
	gh.pushSnapshotToGateway(gs, false)
	gh.pushSnapshotToGateway(gs, false)
	if received.Load() != 1 {
		t.Fatalf("内容未变时应跳过重复推送，期望收到 1 次，实际 %d", received.Load())
	}
	if SnapshotControlTrafficStats().SkippedSnapshots-beforeSkip < 2 {
		t.Fatalf("期望记录至少 2 次跳过快照计数")
	}

	// 应用数量变化后应立即推送一次
	prov.apps.Store(2)
	gh.pushSnapshotToGateway(gs, false)
	if received.Load() != 2 {
		t.Fatalf("内容变更后应触发推送，期望收到 2 次，实际 %d", received.Load())
	}
}

func TestAgentHeartbeatDeltaSlimming(t *testing.T) {
	st := &agentHeartbeatDeltaState{}
	t0 := time.Now()
	makeHB := func(container string) HeartbeatPayload {
		return HeartbeatPayload{
			Arch:        "amd64",
			AppReplicas: map[int64]int{1: 1},
			AppInstances: map[int64][]ReplicaRuntimeInfo{
				1: {{InstanceID: "r0", Container: container, Running: true}},
			},
			HostIPs: []string{"10.0.0.2"},
		}
	}

	hb1 := makeHB("c1")
	st.slim(&hb1, t0)
	if len(hb1.AppInstances) == 0 || len(hb1.HostIPs) == 0 {
		t.Fatalf("首次心跳必须保留完整实例与 HostIPs")
	}

	hb2 := makeHB("c1")
	st.slim(&hb2, t0.Add(20*time.Second))
	if len(hb2.AppInstances) != 0 || len(hb2.HostIPs) != 0 {
		t.Fatalf("内容未变时应省略 AppInstances 与 HostIPs，实际 inst=%d ips=%d", len(hb2.AppInstances), len(hb2.HostIPs))
	}

	hb3 := makeHB("c2")
	st.slim(&hb3, t0.Add(40*time.Second))
	if len(hb3.AppInstances) == 0 || len(hb3.HostIPs) != 0 {
		t.Fatalf("仅实例变更时应回传 AppInstances 且继续省略未变的 HostIPs")
	}

	hb4 := makeHB("c2")
	st.slim(&hb4, t0.Add(6*time.Minute))
	if len(hb4.AppInstances) == 0 || len(hb4.HostIPs) == 0 {
		t.Fatalf("超过 5 分钟兜底周期应全量同步一次")
	}
}

func TestLazyDataLaneScaling(t *testing.T) {
	now := time.Now()
	var lowAt time.Time

	if act := evaluateLazyLaneAction(1, 1, 4, 5, 5, &lowAt, now); act != 0 {
		t.Fatalf("空闲单通道应保持不变，实际 %d", act)
	}
	if act := evaluateLazyLaneAction(1, 1, 4, 32, 32, &lowAt, now); act != 1 {
		t.Fatalf("单通道活跃流达阈值应扩容(+1)，实际 %d", act)
	}
	if act := evaluateLazyLaneAction(4, 1, 4, 100, 300, &lowAt, now); act != 0 {
		t.Fatalf("达到最大通道数时不再扩容，实际 %d", act)
	}
	// 低负载开始计时，未满 5 分钟不缩容
	if act := evaluateLazyLaneAction(3, 1, 4, 1, 2, &lowAt, now); act != 0 {
		t.Fatalf("刚进入低负载不应立刻缩容，实际 %d", act)
	}
	if act := evaluateLazyLaneAction(3, 1, 4, 1, 2, &lowAt, now.Add(4*time.Minute)); act != 0 {
		t.Fatalf("低负载未满 5 分钟不应缩容，实际 %d", act)
	}
	if act := evaluateLazyLaneAction(3, 1, 4, 1, 2, &lowAt, now.Add(6*time.Minute)); act != -1 {
		t.Fatalf("低负载持续超 5 分钟应回收多余通道(-1)，实际 %d", act)
	}
	// 验证 JSON 字段兼容性
	raw, _ := json.Marshal(GatewayHeartbeatPayload{ConnectedAgents: 2, NodeUIDsOmitted: true})
	if !strings.Contains(string(raw), `"node_uids_omitted":true`) {
		t.Fatalf("GatewayHeartbeatPayload 缺少 node_uids_omitted 序列化字段: %s", string(raw))
	}
}
