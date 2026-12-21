package node

import (
	"testing"

	"github.com/gogf/gf/v2/os/gtime"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func TestIsNodePendingConnection(t *testing.T) {
	svc := &Service{hub: tunnel.NewHub()}

	if !svc.isNodePendingConnection(&entity.Nodes{
		NodeUid: "node-pending-01",
		Status:  consts.NodeStatusOffline,
	}) {
		t.Fatalf("从未上报心跳且离线的节点应判定为待接入状态")
	}

	if svc.isNodePendingConnection(&entity.Nodes{
		NodeUid:         "node-ever-online",
		Status:          consts.NodeStatusOffline,
		LastHeartbeatAt: gtime.Now(),
	}) {
		t.Fatalf("曾经上报过心跳的节点不应再判定为待接入状态")
	}

	if svc.isNodePendingConnection(&entity.Nodes{
		NodeUid: "node-online",
		Status:  consts.NodeStatusOnline,
	}) {
		t.Fatalf("在线节点不应判定为待接入状态")
	}

	if got := pendingBootstrapKey(" node-abc123 "); got != "node_boot:node-abc123" {
		t.Fatalf("暂存键名不符合预期: got=%q", got)
	}
}
