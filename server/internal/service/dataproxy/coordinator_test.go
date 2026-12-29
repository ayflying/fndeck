package dataproxy

import (
	"testing"

	dpv1 "github.com/ayflying/fndeck/server/api/datapool/v1"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func TestSelectProxyForAppPriority(t *testing.T) {
	st := &topologyState{
		nodeUIDByID: map[int64]string{
			10: "node-compute-1",
			20: "node-pg-1",
			30: "node-redis-1",
		},
		nodeExtras: map[int64]dataNodeExtra{
			100: {
				ManagedMembers: []dpv1.ManagedMemberMeta{
					{AgentNodeUid: "node-pg-1", Host: "10.7.0.20", Port: 5432, Role: "writer"},
				},
			},
			200: {
				ManagedMembers: []dpv1.ManagedMemberMeta{
					{AgentNodeUid: "node-redis-1", Host: "10.7.0.30", Port: 6379, Role: "master"},
				},
			},
		},
	}

	// 无在线 Agent 时应返回空，触发调用方回退 Hub
	coord := New(tunnel.NewHub())
	ep := coord.resolveEndpointsForApp(&entity.Apps{
		Id:             1,
		AssignedNodeId: 10,
		EnablePostgres: true,
		PgNodeId:       100,
		RedisNodeId:    200,
	}, st)
	if ep.HasAnyProxy() {
		t.Fatalf("无在线 Agent 时不应返回任何数据代理地址，got=%+v", ep)
	}
}

func TestAppDataEndpointsEqual(t *testing.T) {
	a := AppDataEndpoints{HTTPBaseURL: "http://10.7.0.20:18081", PGHost: "10.7.0.20", PGPort: 15432, RedisHost: "10.7.0.30", RedisPort: 16379}
	b := a
	if !a.Equal(b) {
		t.Fatalf("相同端点应判等")
	}
	b.RedisPort = 16380
	if a.Equal(b) {
		t.Fatalf("Redis 端口变更后应判不等")
	}
}

func TestPickReachableHostIP(t *testing.T) {
	if got := pickReachableHostIP([]string{"127.0.0.1", "::1", "10.7.107.102"}); got != "10.7.107.102" {
		t.Fatalf("应跳过回环与 IPv6，选取内网 IPv4，实际=%q", got)
	}
	if got := pickReachableHostIP([]string{"127.0.0.1"}); got != "" {
		t.Fatalf("仅有回环地址时应返回空，实际=%q", got)
	}
}
