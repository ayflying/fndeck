package tunnel

import (
	"net"
	"testing"

	"github.com/hashicorp/yamux"
)

func newMockYamuxPair(t *testing.T) (*yamux.Session, *yamux.Session) {
	t.Helper()
	c1, c2 := net.Pipe()
	s1, err := yamux.Client(c1, NewYamuxConfig())
	if err != nil {
		t.Fatalf("create yamux client failed: %v", err)
	}
	s2, err := yamux.Server(c2, NewYamuxConfig())
	if err != nil {
		t.Fatalf("create yamux server failed: %v", err)
	}
	t.Cleanup(func() {
		_ = s1.Close()
		_ = s2.Close()
	})
	return s1, s2
}

func TestComputeAssignedGatewaysRegionAffinity(t *testing.T) {
	gh := NewGatewayHub(NewHub())
	sEast, _ := newMockYamuxPair(t)
	sHK, _ := newMockYamuxPair(t)

	gh.sessions["gw-hk"] = &gatewaySession{
		gatewayUID: "gw-hk",
		session:    sHK,
		meta: AssignedGateway{
			GatewayUID: "gw-hk",
			Region:     "hk",
			AgentWSURL: "wss://hk.example.com/agent/connect",
			Weight:     500, // 跨区权重更高
		},
	}
	gh.sessions["gw-east"] = &gatewaySession{
		gatewayUID: "gw-east",
		session:    sEast,
		meta: AssignedGateway{
			GatewayUID: "gw-east",
			Region:     "cn-east",
			AgentWSURL: "wss://east.example.com/agent/connect",
			Weight:     100, // 同区权重较低但应优先排第一
		},
	}

	gh.SetNodeRegionResolver(func(nodeUID string) string {
		switch nodeUID {
		case "node-east":
			return "cn-east"
		case "node-us":
			return "us-west"
		default:
			return ""
		}
	})

	// 1. cn-east 节点应优先拿到同区 gw-east（即便 gw-hk 权重更高）
	gotEast := gh.ComputeAssignedGatewaysForNode("node-east")
	if len(gotEast) != 2 || gotEast[0].GatewayUID != "gw-east" {
		t.Fatalf("同区亲和调度失败: got=%+v", gotEast)
	}

	// 2. us-west 节点在无同区网关时自动回退全局按权重排序（gw-hk 排第一）
	gotUS := gh.ComputeAssignedGatewaysForNode("node-us")
	if len(gotUS) != 2 || gotUS[0].GatewayUID != "gw-hk" {
		t.Fatalf("跨区兜底回退失败: got=%+v", gotUS)
	}
}
