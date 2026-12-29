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
	origSettle := postRestoreSettle
	origHooks := getNodeUpgradeHooks()
	postRestoreSettle = 0
	t.Cleanup(func() {
		callNodeSelfUpdateFn = origCall
		watchNodeRecoveryFn = origWatch
		postRestoreSettle = origSettle
		RegisterNodeUpgradeHooks(origHooks)
		stateMu.Lock()
		delete(nodeStates, "node-rollout-1")
		delete(nodeStates, "node-rollout-2")
		delete(nodeStates, "node-uptodate")
		delete(nodeStates, "node-manual-drained")
		stateMu.Unlock()
	})
}

func TestRunNodeCanaryRollout_AutoDrainAndRestoreOrder(t *testing.T) {
	resetAutoUpdateTestHooks(t)

	var events []string
	RegisterNodeUpgradeHooks(NodeUpgradeHooks{
		PrepareNode: func(_ context.Context, nodeID int64, nodeUID, _ string, _ string) (bool, string, error) {
			events = append(events, fmt.Sprintf("prepare:%d:%s", nodeID, nodeUID))
			return true, "evicted", nil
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
		PrepareNode: func(_ context.Context, _ int64, nodeUID, _ string, _ string) (bool, string, error) {
			events = append(events, "prepare:"+nodeUID)
			return false, "", errors.New("evict failed")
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
		PrepareNode: func(_ context.Context, _ int64, nodeUID, _ string, _ string) (bool, string, error) {
			events = append(events, "prepare:"+nodeUID)
			return true, "", nil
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
		PrepareNode: func(_ context.Context, _ int64, nodeUID, _ string, _ string) (bool, string, error) {
			// 手动已排空的节点返回 autoDrained=false；其余返回 true
			return nodeUID != "node-manual-drained", "", nil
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

	wantRestores := []string{"node-uptodate:auto_up_to_date"}
	if !reflect.DeepEqual(restores, wantRestores) {
		t.Fatalf("恢复回调记录不符: got=%v want=%v", restores, wantRestores)
	}
}
