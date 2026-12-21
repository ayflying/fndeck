package datapool

import (
	"strings"
	"testing"

	"github.com/ayflying/fndeck/server/internal/consts"
)

func TestMaskEndpointPreviewNeverLeaksSecret(t *testing.T) {
	pg := MaskEndpointPreview(consts.DataEnginePG, "postgres://fndeck:SuperSecret123!@192.168.50.243:5435/fndeck_apps?sslmode=disable")
	if strings.Contains(pg, "SuperSecret123") || strings.Contains(pg, "fndeck:") {
		t.Fatalf("PG 脱敏摘要泄露了凭据: %q", pg)
	}
	if pg != "192.168.50.243:5435/fndeck_apps" {
		t.Fatalf("PG 脱敏摘要不符合预期: got=%q", pg)
	}

	rc := MaskEndpointPreview(consts.DataEngineRedis, "redis://:MyRedisPwd@10.0.0.1:6380/0,redis://:MyRedisPwd@10.0.0.2:6380/0")
	if strings.Contains(rc, "MyRedisPwd") {
		t.Fatalf("Redis Cluster 脱敏摘要泄露了密码: %q", rc)
	}
	if rc != "10.0.0.1:6380/0, 10.0.0.2:6380/0" {
		t.Fatalf("Redis Cluster 脱敏摘要不符合预期: got=%q", rc)
	}
}

func TestNormalizeDataMode(t *testing.T) {
	if got := normalizeDataMode(consts.DataEnginePG, "", "postgres://a@h:5432/db", "postgres://a@r:5432/db", ""); got != consts.DataModePrimaryReplica {
		t.Fatalf("带只读副本的 PG 应识别为 primary_replica，got=%q", got)
	}
	if got := normalizeDataMode(consts.DataEngineRedis, "", "redis://h1:6379,redis://h2:6379", "", ""); got != consts.DataModeCluster {
		t.Fatalf("多节点无 masterName 的 Redis 应识别为 cluster，got=%q", got)
	}
	if got := normalizeDataMode(consts.DataEngineRedis, "", "redis://s1:26379,redis://s2:26379", "", "mymaster"); got != consts.DataModeSentinel {
		t.Fatalf("带 masterName 的 Redis 应识别为 sentinel，got=%q", got)
	}
}
