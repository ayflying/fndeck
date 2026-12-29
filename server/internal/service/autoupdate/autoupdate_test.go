package autoupdate

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/ayflying/fndeck/server/internal/selfupdate"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func TestNormalizeConfigAndApply(t *testing.T) {
	cfg := NormalizeConfig(Config{
		AutoUpdateAgent:      true,
		AutoUpdateGateway:    false,
		CheckIntervalMin:     1,
		CanaryWaitSec:        5,
		AgentImageOverride:   "  ghcr.nju.edu.cn/ayflying/fndeck-agent:latest  ",
		GatewayImageOverride: " ghcr.nju.edu.cn/ayflying/fndeck-gateway:latest ",
	})
	if cfg.CheckIntervalMin != 2 {
		t.Fatalf("期望最小巡检间隔收敛到 2 分钟，实际 %d", cfg.CheckIntervalMin)
	}
	if cfg.CanaryWaitSec != 20 {
		t.Fatalf("期望最小金丝雀等待收敛到 20 秒，实际 %d", cfg.CanaryWaitSec)
	}
	if cfg.AgentImageOverride != "ghcr.nju.edu.cn/ayflying/fndeck-agent:latest" {
		t.Fatalf("Agent 镜像覆盖未去空格: %q", cfg.AgentImageOverride)
	}
	ApplyConfig(cfg)
	got := CurrentConfig()
	if got.AutoUpdateGateway || !got.AutoUpdateAgent || got.CheckIntervalMin != 2 {
		t.Fatalf("热配置生效异常: %+v", got)
	}
	// 恢复默认避免影响同进程其他用例
	ApplyConfig(DefaultConfig())
}

func TestParseMetaFromJSONAndCooldown(t *testing.T) {
	raw := `{"cpu_percent":12.5,"_agent_version":"0.5.1","_build_commit":"a1b2c3d","_running_image":"ghcr.nju.edu.cn/ayflying/fndeck-agent:latest","_self_update_capable":true,"_self_update_method":"docker"}`
	meta := ParseMetaFromJSON(raw)
	if meta.Version != "0.5.1" || meta.BuildCommit != "a1b2c3d" || !meta.SelfUpdateCapable || meta.SelfUpdateMethod != "docker" {
		t.Fatalf("解析持久化自更新元数据异常: %+v", meta)
	}

	uid := "node-test-cooldown"
	setNodeState(uid, TargetStatus{
		Status:        "up_to_date",
		Message:       "已是最新",
		at:            time.Now(),
		cooldownUntil: time.Now().Add(5 * time.Minute),
	})
	if !isNodeInCooldown(uid, time.Now()) {
		t.Fatalf("期望节点处于冷却窗口内")
	}
	if isNodeInCooldown(uid, time.Now().Add(6*time.Minute)) {
		t.Fatalf("期望冷却时间过后自动解除")
	}
}

func resetAutoUpdateTestHooks(t *testing.T) {
	t.Helper()
	origCall := callNodeSelfUpdateFn
	origWatch := watchNodeRecoveryFn
	origGwCall := callGatewaySelfUpdateFn
	origGwWatch := watchGatewayRecoveryFn
	origSettle := postRestoreSettle
	origHooks := getNodeUpgradeHooks()
	origGwHooks := getGatewayUpgradeHooks()
	origConsensus := hubConsensusCheckFn
	postRestoreSettle = 0
	t.Cleanup(func() {
		callNodeSelfUpdateFn = origCall
		watchNodeRecoveryFn = origWatch
		callGatewaySelfUpdateFn = origGwCall
		watchGatewayRecoveryFn = origGwWatch
		postRestoreSettle = origSettle
		RegisterNodeUpgradeHooks(origHooks)
		RegisterGatewayUpgradeHooks(origGwHooks)
		hubConsensusCheckFn = origConsensus
		stateMu.Lock()
		delete(nodeStates, "node-rollout-1")
		delete(nodeStates, "node-rollout-2")
		delete(nodeStates, "node-uptodate")
		delete(nodeStates, "node-manual-drained")
		delete(nodeStates, "node-deferred")
		delete(gatewayStates, "gw-rollout-1")
		delete(gatewayStates, "gw-rollout-2")
		stateMu.Unlock()
	})
}

func TestRunNodeCanaryRollout_AutoDrainAndRestoreOrder(t *testing.T) {
	resetAutoUpdateTestHooks(t)

	var events []string
	RegisterNodeUpgradeHooks(NodeUpgradeHooks{
		PrepareNode: func(_ context.Context, nodeID int64, nodeUID, _ string, _ string, _ Config) (bool, bool, string, error) {
			events = append(events, fmt.Sprintf("prepare:%d:%s", nodeID, nodeUID))
			return true, false, "evicted", nil
		},
		RestoreNode: func(_ context.Context, nodeID int64, nodeUID, _ string, reason string) error {
			events = append(events, fmt.Sprintf("restore:%d:%s:%s", nodeID, nodeUID, reason))
			return nil
		},
	})
	callNodeSelfUpdateFn = func(_ context.Context, nodeUID string, _ tunnel.SelfUpdateRequest) (*tunnel.SelfUpdateResult, error) {
		events = append(events, "selfupdate:"+nodeUID)
		return &tunnel.SelfUpdateResult{Status: selfupdate.StatusUpdating, Message: "updating"}, nil
	}
	watchNodeRecoveryFn = func(nodeUID, _ string, _ time.Duration) bool {
		events = append(events, "watch:"+nodeUID)
		return true
	}

	agentRolloutRunning.Store(true)
	runNodeCanaryRollout([]nodeCandidate{
		{NodeID: 101, NodeUid: "node-rollout-1", Name: "n1"},
		{NodeID: 102, NodeUid: "node-rollout-2", Name: "n2"},
	}, false, "auto")

	want := []string{
		"prepare:101:node-rollout-1",
		"selfupdate:node-rollout-1",
		"watch:node-rollout-1",
		"restore:101:node-rollout-1:auto_recovered",
		"prepare:102:node-rollout-2",
		"selfupdate:node-rollout-2",
		"watch:node-rollout-2",
		"restore:102:node-rollout-2:auto_recovered",
	}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("顺序滚动排空/恢复事件顺序不符:\ngot:  %v\nwant: %v", events, want)
	}
}

func TestRunNodeCanaryRollout_PrepareFailureAbortsSelfUpdate(t *testing.T) {
	resetAutoUpdateTestHooks(t)

	var events []string
	RegisterNodeUpgradeHooks(NodeUpgradeHooks{
		PrepareNode: func(_ context.Context, _ int64, nodeUID, _ string, _ string, _ Config) (bool, bool, string, error) {
			events = append(events, "prepare:"+nodeUID)
			return false, false, "", errors.New("evict failed")
		},
		RestoreNode: func(_ context.Context, _ int64, nodeUID, _ string, reason string) error {
			events = append(events, "restore:"+nodeUID+":"+reason)
			return nil
		},
	})
	callNodeSelfUpdateFn = func(_ context.Context, nodeUID string, _ tunnel.SelfUpdateRequest) (*tunnel.SelfUpdateResult, error) {
		events = append(events, "selfupdate:"+nodeUID)
		return &tunnel.SelfUpdateResult{Status: selfupdate.StatusUpdating}, nil
	}

	agentRolloutRunning.Store(true)
	runNodeCanaryRollout([]nodeCandidate{
		{NodeID: 101, NodeUid: "node-rollout-1", Name: "n1"},
		{NodeID: 102, NodeUid: "node-rollout-2", Name: "n2"},
	}, false, "auto")

	want := []string{"prepare:node-rollout-1"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("排空驱逐失败后应立即熔断且绝不触发 Agent 重启:\ngot:  %v\nwant: %v", events, want)
	}
}

func TestRunNodeCanaryRollout_TimeoutRestoresAndCircuitBreaks(t *testing.T) {
	resetAutoUpdateTestHooks(t)

	var events []string
	RegisterNodeUpgradeHooks(NodeUpgradeHooks{
		PrepareNode: func(_ context.Context, _ int64, nodeUID, _ string, _ string, _ Config) (bool, bool, string, error) {
			events = append(events, "prepare:"+nodeUID)
			return true, false, "", nil
		},
		RestoreNode: func(_ context.Context, _ int64, nodeUID, _ string, reason string) error {
			events = append(events, "restore:"+nodeUID+":"+reason)
			return nil
		},
	})
	callNodeSelfUpdateFn = func(_ context.Context, nodeUID string, _ tunnel.SelfUpdateRequest) (*tunnel.SelfUpdateResult, error) {
		events = append(events, "selfupdate:"+nodeUID)
		return &tunnel.SelfUpdateResult{Status: selfupdate.StatusUpdating}, nil
	}
	watchNodeRecoveryFn = func(nodeUID, _ string, _ time.Duration) bool {
		events = append(events, "watch:"+nodeUID)
		return false
	}

	agentRolloutRunning.Store(true)
	runNodeCanaryRollout([]nodeCandidate{
		{NodeID: 101, NodeUid: "node-rollout-1", Name: "n1"},
		{NodeID: 102, NodeUid: "node-rollout-2", Name: "n2"},
	}, false, "auto")

	want := []string{
		"prepare:node-rollout-1",
		"selfupdate:node-rollout-1",
		"watch:node-rollout-1",
		"restore:node-rollout-1:auto_timeout_rollback",
	}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("恢复超时后应恢复原节点排空状态并熔断后续节点:\ngot:  %v\nwant: %v", events, want)
	}
}

func TestTriggerSingleNode_UpToDateRestoresAndManualDrainedPreserved(t *testing.T) {
	resetAutoUpdateTestHooks(t)

	var restores []string
	RegisterNodeUpgradeHooks(NodeUpgradeHooks{
		PrepareNode: func(_ context.Context, _ int64, nodeUID, _ string, _ string, _ Config) (bool, bool, string, error) {
			if nodeUID == "node-deferred" {
				return false, true, "单节点池仍有活跃连接，延后", nil
			}
			// 手动已排空的节点返回 autoDrained=false；其余返回 true
			return nodeUID != "node-manual-drained", false, "", nil
		},
		RestoreNode: func(_ context.Context, _ int64, nodeUID, _ string, reason string) error {
			restores = append(restores, nodeUID+":"+reason)
			return nil
		},
	})
	callNodeSelfUpdateFn = func(_ context.Context, nodeUID string, _ tunnel.SelfUpdateRequest) (*tunnel.SelfUpdateResult, error) {
		if nodeUID == "node-uptodate" {
			return &tunnel.SelfUpdateResult{Status: selfupdate.StatusUpToDate}, nil
		}
		return &tunnel.SelfUpdateResult{Status: selfupdate.StatusUpdating}, nil
	}
	watchNodeRecoveryFn = func(_, _ string, _ time.Duration) bool { return true }

	res, autoDrained, err := triggerSingleNode(context.Background(), 201, "node-uptodate", "n-up", "", false, "auto")
	if err != nil || res.Status != selfupdate.StatusUpToDate || autoDrained {
		t.Fatalf("已是最新镜像时应即时解除排空: res=%+v autoDrained=%v err=%v", res, autoDrained, err)
	}

	res2, autoDrained2, err2 := triggerSingleNode(context.Background(), 202, "node-manual-drained", "n-md", "", false, "auto")
	if err2 != nil || res2.Status != selfupdate.StatusUpdating || autoDrained2 {
		t.Fatalf("手动排空节点更新后不应被标记自动解除排空: res=%+v autoDrained=%v err=%v", res2, autoDrained2, err2)
	}

	res3, autoDrained3, err3 := triggerSingleNode(context.Background(), 203, "node-deferred", "n-def", "", false, "auto")
	if err3 != nil || res3.Status != "deferred" || autoDrained3 {
		t.Fatalf("单副本活跃连接延后场景应平滑跳过: res=%+v autoDrained=%v err=%v", res3, autoDrained3, err3)
	}

	wantRestores := []string{"node-uptodate:auto_up_to_date"}
	if !reflect.DeepEqual(restores, wantRestores) {
		t.Fatalf("恢复回调记录不符: got=%v want=%v", restores, wantRestores)
	}
}

func TestEvaluateHubConsensus(t *testing.T) {
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.Local)
	self := HubInstanceInfo{ID: "http://hub-1:8000", Version: "0.5.2", Commit: "bbbbbbb", Online: true}
	peerOld := HubInstanceInfo{ID: "http://hub-2:8000", Version: "0.5.1", Commit: "aaaaaaa", Online: true}
	peerNew := HubInstanceInfo{ID: "http://hub-2:8000", Version: "0.5.2", Commit: "bbbbbbb", Online: true}
	peerDraining := HubInstanceInfo{ID: "http://hub-2:8000", Version: "0.5.2", Commit: "bbbbbbb", Online: true, Draining: true}

	// 1. 已知成员 hub-2 正在重启离线，必须拦住防止 hub-1 抢跑
	ready, since, sum := evaluateHubConsensus(self, []HubInstanceInfo{self, peerOld}, []HubInstanceInfo{self}, 2, now, time.Time{}, 20*time.Second)
	if ready || !since.IsZero() || sum.OnlineCount != 1 {
		t.Fatalf("hub-2 重启离线期间不应放行: ready=%v since=%v sum=%+v", ready, since, sum)
	}

	// 2. hub-2 在线但版本仍是旧版，必须拦住
	ready, since, _ = evaluateHubConsensus(self, []HubInstanceInfo{self, peerOld}, []HubInstanceInfo{self, peerOld}, 2, now, time.Time{}, 20*time.Second)
	if ready || !since.IsZero() {
		t.Fatalf("hub-2 版本未对齐时不应放行: ready=%v", ready)
	}

	// 3. hub-2 正在排空，必须拦住
	ready, since, _ = evaluateHubConsensus(self, []HubInstanceInfo{self, peerDraining}, []HubInstanceInfo{self, peerDraining}, 2, now, time.Time{}, 20*time.Second)
	if ready || !since.IsZero() {
		t.Fatalf("hub-2 排空期间不应放行: ready=%v", ready)
	}

	// 4. 双 Hub 刚对齐 -> 进入 20s 稳定观测期
	ready, since, sum = evaluateHubConsensus(self, []HubInstanceInfo{self, peerNew}, []HubInstanceInfo{self, peerNew}, 2, now, time.Time{}, 20*time.Second)
	if ready || since.IsZero() || !sum.Aligned {
		t.Fatalf("刚对齐应先进入稳定观测窗: ready=%v since=%v sum=%+v", ready, since, sum)
	}

	// 5. 稳定满 20s 后放行
	ready, _, sum = evaluateHubConsensus(self, []HubInstanceInfo{self, peerNew}, []HubInstanceInfo{self, peerNew}, 2, now.Add(21*time.Second), since, 20*time.Second)
	if !ready || !sum.Ready {
		t.Fatalf("双 Hub 对齐稳定 20s 后应放行: ready=%v sum=%+v", ready, sum)
	}
}

func TestMaintenanceWindow(t *testing.T) {
	if err := ValidateMaintenanceWindow(""); err != nil {
		t.Fatalf("空维护窗应合法: %v", err)
	}
	if err := ValidateMaintenanceWindow("03:00-06:00"); err != nil {
		t.Fatalf("标准维护窗应合法: %v", err)
	}
	if err := ValidateMaintenanceWindow("bad-window"); err == nil {
		t.Fatalf("非法维护窗应返回校验错误")
	}

	t0400 := time.Date(2026, 12, 29, 4, 0, 0, 0, time.Local)
	t1400 := time.Date(2026, 12, 29, 14, 0, 0, 0, time.Local)
	t2330 := time.Date(2026, 12, 29, 23, 30, 0, 0, time.Local)
	if !IsWithinMaintenanceWindow("03:00-06:00", t0400) || IsWithinMaintenanceWindow("03:00-06:00", t1400) {
		t.Fatalf("日内维护窗判定异常")
	}
	if !IsWithinMaintenanceWindow("23:00-05:00", t2330) || !IsWithinMaintenanceWindow("23:00-05:00", t0400) || IsWithinMaintenanceWindow("23:00-05:00", t1400) {
		t.Fatalf("跨午夜维护窗判定异常")
	}
}

func TestRunSerializedAutoRollout_GatewayBeforeAgent(t *testing.T) {
	resetAutoUpdateTestHooks(t)

	var events []string
	RegisterGatewayUpgradeHooks(GatewayUpgradeHooks{
		PrepareGateway: func(_ context.Context, gwID int64, gwUID, _ string, _ string, _ Config) (bool, bool, string, error) {
			events = append(events, fmt.Sprintf("gw_prepare:%d:%s", gwID, gwUID))
			return true, false, "drained", nil
		},
		RestoreGateway: func(_ context.Context, gwID int64, gwUID, _ string, reason string) error {
			events = append(events, fmt.Sprintf("gw_restore:%d:%s:%s", gwID, gwUID, reason))
			return nil
		},
	})
	callGatewaySelfUpdateFn = func(_ context.Context, gwUID string, _ tunnel.SelfUpdateRequest) (*tunnel.SelfUpdateResult, error) {
		events = append(events, "gw_selfupdate:"+gwUID)
		return &tunnel.SelfUpdateResult{Status: selfupdate.StatusUpdating}, nil
	}
	watchGatewayRecoveryFn = func(gwUID, _ string, _ time.Duration) bool {
		events = append(events, "gw_watch:"+gwUID)
		return true
	}

	RegisterNodeUpgradeHooks(NodeUpgradeHooks{
		PrepareNode: func(_ context.Context, nodeID int64, nodeUID, _ string, _ string, _ Config) (bool, bool, string, error) {
			events = append(events, fmt.Sprintf("node_prepare:%d:%s", nodeID, nodeUID))
			return true, false, "evicted", nil
		},
		RestoreNode: func(_ context.Context, nodeID int64, nodeUID, _ string, reason string) error {
			events = append(events, fmt.Sprintf("node_restore:%d:%s:%s", nodeID, nodeUID, reason))
			return nil
		},
	})
	callNodeSelfUpdateFn = func(_ context.Context, nodeUID string, _ tunnel.SelfUpdateRequest) (*tunnel.SelfUpdateResult, error) {
		events = append(events, "node_selfupdate:"+nodeUID)
		return &tunnel.SelfUpdateResult{Status: selfupdate.StatusUpdating}, nil
	}
	watchNodeRecoveryFn = func(nodeUID, _ string, _ time.Duration) bool {
		events = append(events, "node_watch:"+nodeUID)
		return true
	}

	pipelineRolloutRunning.Store(true)
	runSerializedAutoRollout(
		[]gatewayCandidate{{GatewayID: 1, GatewayUid: "gw-rollout-1", Name: "gw1"}},
		[]nodeCandidate{{NodeID: 101, NodeUid: "node-rollout-1", Name: "n1"}},
		"auto",
	)

	want := []string{
		"gw_prepare:1:gw-rollout-1",
		"gw_selfupdate:gw-rollout-1",
		"gw_watch:gw-rollout-1",
		"gw_restore:1:gw-rollout-1:auto_recovered",
		"node_prepare:101:node-rollout-1",
		"node_selfupdate:node-rollout-1",
		"node_watch:node-rollout-1",
		"node_restore:101:node-rollout-1:auto_recovered",
	}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("严格串行流水线（先网关后算力节点）顺序不符:\ngot:  %v\nwant: %v", events, want)
	}
}
