package node

import (
	"testing"
	"time"

	"github.com/gogf/gf/v2/os/gtime"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func TestPickLowestLoadNode(t *testing.T) {
	// 1. 无资源指标时严格按已绑定应用数最少者均衡分配
	n1 := &entity.Nodes{Id: 1, Name: "node-1"}
	n2 := &entity.Nodes{Id: 2, Name: "node-2"}
	n3 := &entity.Nodes{Id: 3, Name: "node-3"}
	got := pickLowestLoadNode([]*entity.Nodes{n1, n2, n3}, map[int64]int{1: 5, 2: 1, 3: 3})
	if got == nil || got.Id != 2 {
		t.Fatalf("无指标时应选中绑定应用最少的节点 2，got=%+v", got)
	}

	// 2. 有真实心跳资源指标时，优先选中可用内存更充裕且 CPU 负载更低的节点
	rich := &entity.Nodes{
		Id:          10,
		Name:        "high-mem",
		MetricsJson: `{"mem_total_mb":16384,"mem_used_mb":4096,"cpu_used_pct":12.5}`,
	}
	tight := &entity.Nodes{
		Id:          11,
		Name:        "low-mem",
		MetricsJson: `{"mem_total_mb":4096,"mem_used_mb":3600,"cpu_used_pct":85.0}`,
	}
	got = pickLowestLoadNode([]*entity.Nodes{tight, rich}, map[int64]int{10: 2, 11: 1})
	if got == nil || got.Id != 10 {
		t.Fatalf("资源充裕节点应获得更高调度优先级，got=%+v", got)
	}
}

func TestIsNodeEligibleForFailover(t *testing.T) {
	svc := &Service{hub: tunnel.NewHub()}
	t.Setenv("FNDECK_FAILOVER_GRACE_SEC", "30")

	// 刚离线 5 秒（未满宽限期）不应误触发故障转移
	recent := &entity.Nodes{
		Id:        1,
		NodeUid:   "node-recent",
		Status:    consts.NodeStatusOffline,
		UpdatedAt: gtime.New(time.Now().Add(-5 * time.Second)),
	}
	if svc.IsNodeEligibleForFailover(recent) {
		t.Fatalf("离线未超过宽限期的节点不应立即触发漂移")
	}

	// 离线 45 秒（超过 30 秒宽限期）应允许故障转移
	stale := &entity.Nodes{
		Id:        2,
		NodeUid:   "node-stale",
		Status:    consts.NodeStatusOffline,
		UpdatedAt: gtime.New(time.Now().Add(-45 * time.Second)),
	}
	if !svc.IsNodeEligibleForFailover(stale) {
		t.Fatalf("离线超过宽限期的节点应允许自动故障转移")
	}

	// 处于 draining 维护态的离线节点应立即允许漂移
	draining := &entity.Nodes{
		Id:        3,
		NodeUid:   "node-drain",
		Status:    consts.NodeStatusDraining,
		UpdatedAt: gtime.New(time.Now()),
	}
	if !svc.IsNodeEligibleForFailover(draining) {
		t.Fatalf("维护态 draining 节点应立即允许故障转移")
	}
}
