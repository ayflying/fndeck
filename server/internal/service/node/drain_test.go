package node

import (
	"testing"

	"github.com/ayflying/fndeck/server/internal/consts"
)

func TestResolveNodeEffectiveStatusPreservesDraining(t *testing.T) {
	// 1. 显式排空维护态：无论隧道在线或断线，对外状态都必须稳定呈现 draining
	if got := resolveNodeEffectiveStatus(consts.NodeStatusDraining, true); got != consts.NodeStatusDraining {
		t.Fatalf("在线排空节点应保持 draining，实际得到 %q", got)
	}
	if got := resolveNodeEffectiveStatus(consts.NodeStatusDraining, false); got != consts.NodeStatusDraining {
		t.Fatalf("离线维护中的排空节点应保持 draining，实际得到 %q", got)
	}

	// 2. 非排空节点：随隧道连通态呈现 online / offline
	if got := resolveNodeEffectiveStatus(consts.NodeStatusOffline, true); got != consts.NodeStatusOnline {
		t.Fatalf("隧道在线的非排空节点应为 online，实际得到 %q", got)
	}
	if got := resolveNodeEffectiveStatus(consts.NodeStatusOffline, false); got != consts.NodeStatusOffline {
		t.Fatalf("隧道离线的非排空节点应为 offline，实际得到 %q", got)
	}
	if got := resolveNodeEffectiveStatus("", false); got != consts.NodeStatusOffline {
		t.Fatalf("空状态离线节点应回落 offline，实际得到 %q", got)
	}
}

func TestHeartbeatCoordinatorSyncDrainingState(t *testing.T) {
	coord := newHeartbeatCoordinator()
	coord.SyncDrainingState("node-drain-test", true)
	if got := coord.slots["node-drain-test"].lastPersisted; got != consts.NodeStatusDraining {
		t.Fatalf("开启排空后槽位状态应为 draining，实际得到 %q", got)
	}
	coord.SyncDrainingState("node-drain-test", false)
	if got := coord.slots["node-drain-test"].lastPersisted; got != "" {
		t.Fatalf("取消排空后槽位应清空以触发下次心跳即时落库，实际得到 %q", got)
	}
}
