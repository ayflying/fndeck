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

func TestEndpointsSummaryRoundTrip(t *testing.T) {
	full := AppDataEndpoints{
		HTTPBaseURL: "http://10.7.107.102:18081",
		PGHost:      "10.7.166.87",
		PGPort:      15432,
		RedisHost:   "10.7.107.102",
		RedisPort:   16379,
	}
	sum := full.Summary()
	if sum != "pg=10.7.166.87:15432|rd=10.7.107.102:16379|http=http://10.7.107.102:18081" {
		t.Fatalf("摘要编码不符合预期: %q", sum)
	}
	parsed := ParseEndpointsSummary(sum)
	if !parsed.Equal(full) {
		t.Fatalf("摘要反解不一致: got=%+v want=%+v", parsed, full)
	}

	emptySum := (AppDataEndpoints{}).Summary()
	if emptySum != "pg=|rd=|http=" {
		t.Fatalf("空端点也应生成明确格式串以区分旧版 Agent，got=%q", emptySum)
	}
	if p := ParseEndpointsSummary(emptySum); p.HasAnyProxy() {
		t.Fatalf("空摘要反解不应有端点: %+v", p)
	}
}

func TestEvaluateDataEnvDrift(t *testing.T) {
	appWithPG := &entity.Apps{Id: 7, EnablePostgres: true, PgNodeId: 12, RedisNodeId: 9}
	want := AppDataEndpoints{
		HTTPBaseURL: "http://10.7.107.102:18081",
		PGHost:      "10.7.107.102",
		PGPort:      15433,
		RedisHost:   "10.7.107.102",
		RedisPort:   16379,
	}
	live := liveProxySets{
		pg:    map[string]bool{"10.7.107.102:15433": true, "10.7.166.87:15432": true},
		redis: map[string]bool{"10.7.107.102:16379": true},
		http:  map[string]bool{"http://10.7.107.102:18081": true},
	}

	// 1. 休眠/运行中副本漏注 DATABASE_URL（典型滚动窗口期场景）-> 必须立即自愈
	gotMissingPG := AppDataEndpoints{
		HTTPBaseURL: "http://10.7.107.102:18081",
		RedisHost:   "10.7.107.102",
		RedisPort:   16379,
	}
	if reason, need := evaluateDataEnvDrift(appWithPG, gotMissingPG, want, false, live); !need || reason != "missing_pg_proxy_healed" {
		t.Fatalf("缺失 PG 代理时应触发 missing_pg_proxy_healed，got=(%q, %v)", reason, need)
	}
	if reason, need := evaluateDataEnvDrift(appWithPG, gotMissingPG, want, true, live); !need || reason != "missing_pg_proxy_healed" {
		t.Fatalf("运行中应用缺失 PG 代理时也应触发 missing_pg_proxy_healed，got=(%q, %v)", reason, need)
	}

	// 2. 运行中副本当前使用的 15432 已失效（端口顺延为 15433）-> 立即平滑替换
	gotStalePort := want
	gotStalePort.PGPort = 15432
	if reason, need := evaluateDataEnvDrift(appWithPG, gotStalePort, want, true, live); !need || reason != "stale_pg_proxy_replaced" {
		t.Fatalf("原 PG 代理端口已下线时应触发 stale_pg_proxy_replaced，got=(%q, %v)", reason, need)
	}

	// 3. 运行中副本连着另一台仍在线健康的 243:15432 -> 不应无谓重启打断活跃连接
	gotOtherHealthy := want
	gotOtherHealthy.PGHost = "10.7.166.87"
	gotOtherHealthy.PGPort = 15432
	if reason, need := evaluateDataEnvDrift(appWithPG, gotOtherHealthy, want, true, live); need {
		t.Fatalf("运行中副本原代理仍在线健康时不应重启，got=(%q, %v)", reason, need)
	}

	// 4. 休眠态冷备壳连着 243:15432，本机 140:15433 恢复后 -> 无感重建冷备壳切回同机最优端点
	if reason, need := evaluateDataEnvDrift(appWithPG, gotOtherHealthy, want, false, live); !need || reason != "sleeping_shell_endpoint_optimized" {
		t.Fatalf("休眠冷备壳应静默优化至同机最优端点，got=(%q, %v)", reason, need)
	}

	// 5. 缺失 Redis 代理 -> 立即自愈
	gotMissingRedis := want
	gotMissingRedis.RedisHost = ""
	gotMissingRedis.RedisPort = 0
	if reason, need := evaluateDataEnvDrift(appWithPG, gotMissingRedis, want, true, live); !need || reason != "missing_redis_proxy_healed" {
		t.Fatalf("缺失 Redis 代理时应触发 missing_redis_proxy_healed，got=(%q, %v)", reason, need)
	}

	// 6. 端点完全一致 -> 无需刷新
	if reason, need := evaluateDataEnvDrift(appWithPG, want, want, false, live); need {
		t.Fatalf("端点完全一致时不应触发刷新，got=(%q, %v)", reason, need)
	}
}
