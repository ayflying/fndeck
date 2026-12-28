package datapool

import (
	"strings"
	"testing"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

func TestExtractMemberSummaries(t *testing.T) {
	pgNode := &entity.DataNodes{
		Id:         1,
		EngineType: consts.DataEnginePG,
		Mode:       consts.DataModePrimaryReplica,
	}
	pgMembers := extractMemberSummaries(
		pgNode,
		"postgres://fndeck_apps:pwd@10.7.107.102:15435/fndeck_apps?sslmode=disable",
		"postgres://fndeck_apps:pwd@10.7.166.87:15436/fndeck_apps?sslmode=disable",
	)
	if len(pgMembers) != 2 || pgMembers[0].Role != "writer" || pgMembers[0].Removable || pgMembers[1].Role != "reader" || !pgMembers[1].Removable {
		t.Fatalf("PG 静态成员摘要异常: %+v", pgMembers)
	}

	redisNode := &entity.DataNodes{
		Id:         2,
		EngineType: consts.DataEngineRedis,
		Mode:       consts.DataModeCluster,
	}
	redisMembers := extractMemberSummaries(
		redisNode,
		"redis://:pwd@10.7.107.102:16380,redis://:pwd@10.7.166.87:6380,redis://:pwd@10.7.122.184:6380",
		"",
	)
	if len(redisMembers) != 3 || !redisMembers[0].Removable || redisMembers[1].Addr != "10.7.166.87:6380" {
		t.Fatalf("Redis Cluster 静态成员摘要异常: %+v", redisMembers)
	}
}

func TestRemoveRedisMemberFromDSN(t *testing.T) {
	raw := "redis://:Pass1@10.7.107.102:16380,redis://:Pass1@10.7.166.87:6380,redis://:Pass1@10.7.122.184:6380"
	next, remain, removed := removeRedisMemberFromDSN(raw, "10.7.166.87:6380")
	if !removed || remain != 2 {
		t.Fatalf("期望移除成功并剩 2 个节点，实际 removed=%v remain=%d next=%s", removed, remain, next)
	}
	if strings.Contains(next, "10.7.166.87") {
		t.Fatalf("目标地址未被移除: %s", next)
	}

	_, _, removedMiss := removeRedisMemberFromDSN(next, "10.7.166.87:6380")
	if removedMiss {
		t.Fatalf("不存在的地址不应返回 removed=true")
	}
}

func TestRedisInfoParsingAndHostMetricsAttach(t *testing.T) {
	rawInfo := strings.Join([]string{
		"# Server",
		"redis_version:7.4.2",
		"uptime_in_seconds:1000",
		"# CPU",
		"used_cpu_sys:12.5",
		"used_cpu_user:7.5",
		"# Keyspace",
		"db0:keys=120,expires=10,avg_ttl=0",
		"db1:keys=30,expires=0,avg_ttl=0",
	}, "\r\n")
	kv := parseRedisInfoKV(rawInfo)
	if kv["redis_version"] != "7.4.2" {
		t.Fatalf("redis_version 解析异常: %q", kv["redis_version"])
	}
	if total := sumRedisKeyspaceKeys(kv); total != 150 {
		t.Fatalf("期望总 Key 数为 150，实际 %d", total)
	}
	if pct := computeRedisProcessCPUPercent("unit-test-redis:6380", kv); pct != 2.0 {
		t.Fatalf("期望首次进程平均 CPU 为 2.0%%，实际 %v", pct)
	}

	// PG 成员自动匹配同 IP 算力节点宿主机 CPU/内存
	pgDetail := newEmptyMemberDetail("10.7.107.102:15435", "writer", "写入器主库", false)
	attachHostMetrics(&pgDetail, "10.7.107.102:15435", map[string]hostMetricRef{
		"10.7.107.102": {NodeName: "140", CpuPercent: 18.4, MemPercent: 42.1},
	})
	if pgDetail.CpuSource != "host_agent" || pgDetail.CpuPercent != 18.4 || pgDetail.HostNodeName != "140" {
		t.Fatalf("宿主机指标关联异常: %+v", pgDetail)
	}
}

func TestParseRedisClusterSlotRangesAndShortPGVersion(t *testing.T) {
	raw := "aaa 10.7.107.102:16380@26380 myself,master - 0 1 1 connected 0-5460\nbbb 10.7.166.87:6380@16380 master - 0 1 2 connected 5461-10922"
	ranges := parseRedisClusterSlotRanges(raw)
	if ranges["10.7.107.102:16380"] != "0-5460" || ranges["10.7.166.87:6380"] != "5461-10922" {
		t.Fatalf("槽位区间解析异常: %+v", ranges)
	}
	if got := shortenPGVersion("PostgreSQL 16.16 on x86_64-pc-linux-musl"); got != "PostgreSQL 16.16" {
		t.Fatalf("PG 版本精简异常: %q", got)
	}
}

func TestFormatRedisServerVersionAndSyncExtraVersions(t *testing.T) {
	if got := formatRedisServerVersion(map[string]string{"redis_version": "8.0.2"}, false); got != "Redis 8.0.2" {
		t.Fatalf("Redis 版本格式化异常: %q", got)
	}
	if got := formatRedisServerVersion(map[string]string{"redis_version": "8.0.2"}, true); got != "Redis Sentinel 8.0.2" {
		t.Fatalf("Redis Sentinel 版本格式化异常: %q", got)
	}
	if got := formatRedisServerVersion(map[string]string{"valkey_version": "8.1.0", "redis_version": "7.2.4"}, false); got != "Valkey 8.1.0" {
		t.Fatalf("Valkey 应优先于 redis_version 展示，实际: %q", got)
	}
	if got := formatRedisServerVersion(map[string]string{"valkey_version": "8.1.0"}, true); got != "Valkey Sentinel 8.1.0" {
		t.Fatalf("Valkey Sentinel 版本格式化异常: %q", got)
	}
	if got := formatRedisServerVersion(nil, false); got != "" {
		t.Fatalf("空 INFO 应返回空字符串，实际: %q", got)
	}

	extra := &nodeExtra{}
	members := []v1.DataNodeMemberDetail{
		{Addr: "10.0.0.1:26379", Role: "sentinel", Version: "Redis Sentinel 8.0.2"},
		{Addr: "10.0.0.1:6379", Role: "master", Version: "Redis 8.0.2"},
		{Addr: "10.0.0.2:6379", Role: "replica", Version: "Redis 8.0.2"},
	}
	if !syncExtraVersionsFromDetails(extra, members) {
		t.Fatalf("首次同步版本号应返回 changed=true")
	}
	if extra.EngineVersion != "Redis 8.0.2" {
		t.Fatalf("主版本号应优先取非哨兵实例，实际: %q", extra.EngineVersion)
	}
	if extra.MemberVersions["10.0.0.1:26379"] != "Redis Sentinel 8.0.2" || extra.MemberVersions["10.0.0.2:6379"] != "Redis 8.0.2" {
		t.Fatalf("成员版本映射异常: %+v", extra.MemberVersions)
	}
	// 幂等检查：再次同步相同版本应返回 changed=false
	if syncExtraVersionsFromDetails(extra, members) {
		t.Fatalf("重复同步相同版本不应标记变更")
	}
}
