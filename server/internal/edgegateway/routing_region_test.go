package edgegateway

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func TestSelectRouteTargetInstanceAndStickyAndRegion(t *testing.T) {
	sel := NewBackendSelector()
	route := &tunnel.EdgeAppRoute{
		AppID:           101,
		AssignedNodeUID: "node-east-1",
		RoutingStrategy: consts.RoutingConsistentHash,
		StickyKey:       "query:room_id",
		Backends: []tunnel.EdgeAppBackend{
			{NodeUID: "node-east-1", Region: "cn-east", Weight: 100, ReadyReplicas: 2, ActiveConns: 10},
			{NodeUID: "node-hk-1", Region: "hk", Weight: 100, ReadyReplicas: 2, ActiveConns: 2},
		},
	}

	// 1. consistent_hash 必须透传 StickyKey 且在不同地域边缘网关得到 100% 相同的目标节点（严防跨区房间脑裂）
	reqEast := httptest.NewRequest(http.MethodGet, "https://game-ws.fn.test/ws?room_id=room-9988", nil)
	tgtFromEast := sel.SelectRouteTarget(route, reqEast, "1.2.3.4", "cn-east", nil)
	tgtFromHK := sel.SelectRouteTarget(route, reqEast, "1.2.3.4", "hk", nil)
	if tgtFromEast.NodeUID == "" || tgtFromEast.NodeUID != tgtFromHK.NodeUID {
		t.Fatalf("同 room_id 跨地域边缘网关路由不一致: east=%s hk=%s", tgtFromEast.NodeUID, tgtFromHK.NodeUID)
	}
	if tgtFromEast.StickyKey != "room-9988" {
		t.Fatalf("期望透传 StickyKey=room-9988，实际=%q", tgtFromEast.StickyKey)
	}

	// 2. 显式 X-Fndeck-Instance: <node_uid>/<instance_id> 对本应用合法后端精准定向
	reqPin := httptest.NewRequest(http.MethodGet, "https://game-ws.fn.test/ws", nil)
	reqPin.Header.Set("X-Fndeck-Instance", "node-hk-1/r1")
	tgtPin := sel.SelectRouteTarget(route, reqPin, "1.2.3.4", "cn-east", nil)
	if tgtPin.NodeUID != "node-hk-1" || tgtPin.InstanceID != "r1" {
		t.Fatalf("显式实例定向失败: got node=%s inst=%s", tgtPin.NodeUID, tgtPin.InstanceID)
	}

	// 3. 安全红线：显式定向到非本应用节点时必须忽略，不得越权跳转
	reqEvil := httptest.NewRequest(http.MethodGet, "https://game-ws.fn.test/ws", nil)
	reqEvil.Header.Set("X-Fndeck-Instance", "node-other-tenant/r0")
	tgtEvil := sel.SelectRouteTarget(route, reqEvil, "1.2.3.4", "cn-east", nil)
	if tgtEvil.NodeUID == "node-other-tenant" {
		t.Fatalf("安全漏洞：允许了越权定向到非本应用节点 %s", tgtEvil.NodeUID)
	}

	// 4. 非粘性策略（least_conn）优先同区节点，即使跨区节点连接数更少也优先本区低延迟；无同区节点时自动回退全局
	lcRoute := &tunnel.EdgeAppRoute{
		AppID:           102,
		AssignedNodeUID: "node-east-1",
		RoutingStrategy: consts.RoutingLeastConn,
		Backends: []tunnel.EdgeAppBackend{
			{NodeUID: "node-east-1", Region: "cn-east", Weight: 100, ActiveConns: 50},
			{NodeUID: "node-hk-1", Region: "hk", Weight: 100, ActiveConns: 1},
		},
	}
	reqLC := httptest.NewRequest(http.MethodGet, "https://api-ws.fn.test/ping", nil)
	tgtSameReg := sel.SelectRouteTarget(lcRoute, reqLC, "1.2.3.4", "cn-east", nil)
	if tgtSameReg.NodeUID != "node-east-1" {
		t.Fatalf("同区亲和未生效: 期望 node-east-1，实际=%s", tgtSameReg.NodeUID)
	}
	// 无匹配地域（如 us-west）时自动回退全局最少连接（node-hk-1）
	tgtFallback := sel.SelectRouteTarget(lcRoute, reqLC, "1.2.3.4", "us-west", nil)
	if tgtFallback.NodeUID != "node-hk-1" {
		t.Fatalf("跨区兜底未生效: 期望全局最少连接 node-hk-1，实际=%s", tgtFallback.NodeUID)
	}
}
