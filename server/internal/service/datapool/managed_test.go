package datapool

import (
	"strings"
	"testing"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

func TestBuildManagedPGSpecs(t *testing.T) {
	// 默认 PG 19 布局：卷挂 /var/lib/postgresql，PGDATA 为 /var/lib/postgresql/19/docker
	meta19 := v1.ManagedMemberMeta{
		ContainerName:  "fndeck-fndeck_apps",
		Image:          "postgres:19-alpine",
		VolumeName:     "fndeck_fndeck_apps_data",
		Host:           "10.7.107.102",
		Port:           15435,
		DbName:         "fndeck_apps",
		MaxConnections: 300,
		SharedBuffers:  "256MB",
	}
	spec := buildManagedPGPrimarySpec(meta19, "SecretPass123")
	if spec.ContainerName != "fndeck-fndeck_apps" || spec.VolumeName != "fndeck_fndeck_apps_data" || spec.MountPath != "/var/lib/postgresql" {
		t.Fatalf("unexpected pg19 container/volume/mount: %+v", spec)
	}
	if len(spec.Ports) != 1 || spec.Ports[0].HostPort != 15435 || spec.Ports[0].ContainerPort != 5432 {
		t.Fatalf("unexpected pg ports: %+v", spec.Ports)
	}
	script := strings.Join(spec.Entrypoint, " ")
	for _, want := range []string{"wal_level=replica", "max_connections=300", "shared_buffers=256MB", "/var/lib/postgresql/19/docker/pg_hba.conf"} {
		if !strings.Contains(script, want) {
			t.Fatalf("pg19 primary script missing %q: %s", want, script)
		}
	}

	replicaMeta := meta19
	replicaMeta.ContainerName = "fndeck-fndeck_apps-replica"
	replicaMeta.Port = 15436
	repSpec := buildManagedPGReplicaSpec(replicaMeta, &parsedPGDSN{
		Host:     "10.7.107.102",
		Port:     15435,
		User:     "fndeck_apps",
		Password: "SecretPass123",
	})
	if repSpec.MountPath != "/var/lib/postgresql" {
		t.Fatalf("pg19 replica mountPath mismatch: %s", repSpec.MountPath)
	}
	repScript := strings.Join(repSpec.Entrypoint, " ")
	for _, want := range []string{"pg_basebackup", "--compress=server-gzip", "-c fast", "/var/lib/postgresql/19/docker/standby.signal", "hot_standby=on", "max_connections=300"} {
		if !strings.Contains(repScript, want) {
			t.Fatalf("pg19 replica script missing %q: %s", want, repScript)
		}
	}

	// 兼容存量 PG 16 布局：卷继续挂在 /var/lib/postgresql/data 不破卷
	meta16 := meta19
	meta16.Image = "postgres:16-alpine"
	spec16 := buildManagedPGPrimarySpec(meta16, "SecretPass123")
	if spec16.MountPath != "/var/lib/postgresql/data" {
		t.Fatalf("pg16 primary mountPath should keep legacy path, got %s", spec16.MountPath)
	}
}

func TestBuildManagedRedisSpecsAcrossModes(t *testing.T) {
	base := v1.ManagedMemberMeta{
		ContainerName:   "fndeck-redis-kv-01",
		Image:           "redis:8-alpine",
		VolumeName:      "fndeck_redis_kv_01_data",
		Host:            "10.7.107.102",
		Port:            6380,
		SentinelPort:    26380,
		MaxMemoryMb:     1024,
		MaxMemoryPolicy: "allkeys-lfu",
		AppendOnly:      true,
	}

	// 单机模式
	standalone := buildManagedRedisSpec(consts.DataModeStandalone, base, "PassWord99", "", 0)
	if len(standalone.Ports) != 1 || standalone.Ports[0].HostPort != 6380 {
		t.Fatalf("standalone ports mismatch: %+v", standalone.Ports)
	}
	cmdStr := strings.Join(standalone.Cmd, " ")
	if strings.Contains(cmdStr, "--cluster-enabled") {
		t.Fatalf("standalone must not enable cluster mode: %s", cmdStr)
	}
	if !strings.Contains(cmdStr, "--maxmemory 1024mb") || !strings.Contains(cmdStr, "--maxmemory-policy allkeys-lfu") {
		t.Fatalf("standalone params missing: %s", cmdStr)
	}

	// 分片集群模式（自动映射 +10000 总线端口）
	cluster := buildManagedRedisSpec(consts.DataModeCluster, base, "PassWord99", "", 0)
	if len(cluster.Ports) != 2 || cluster.Ports[1].HostPort != 16380 {
		t.Fatalf("cluster bus port mismatch: %+v", cluster.Ports)
	}
	clusterCmd := strings.Join(cluster.Cmd, " ")
	for _, want := range []string{"--cluster-enabled yes", "--cluster-announce-ip 10.7.107.102", "--cluster-announce-bus-port 16380"} {
		if !strings.Contains(clusterCmd, want) {
			t.Fatalf("cluster cmd missing %q: %s", want, clusterCmd)
		}
	}

	// 哨兵模式（主库 + 伴随哨兵容器）
	sentinel := buildManagedRedisSentinelSpec(base, "PassWord99", "mymaster", "10.7.107.102", 6380)
	if sentinel.ContainerName != "fndeck-redis-kv-01-sentinel" || len(sentinel.Ports) != 1 || sentinel.Ports[0].HostPort != 26380 {
		t.Fatalf("sentinel spec mismatch: %+v", sentinel)
	}
	sentScript := strings.Join(sentinel.Entrypoint, "\n")
	for _, want := range []string{"sentinel monitor mymaster 10.7.107.102 6380 2", "sentinel auth-pass mymaster PassWord99"} {
		if !strings.Contains(sentScript, want) {
			t.Fatalf("sentinel script missing %q: %s", want, sentScript)
		}
	}
}

func TestSanitizeManagedHelpers(t *testing.T) {
	if got := sanitizePGSharedBuffers("512mb"); got != "512MB" {
		t.Fatalf("expected 512MB, got %q", got)
	}
	if got := sanitizePGSharedBuffers("128MB; rm -rf /"); got != "128MB" {
		t.Fatalf("injection must fallback to 128MB, got %q", got)
	}
	if got := sanitizeRedisPolicy("INVALID_POLICY"); got != "allkeys-lru" {
		t.Fatalf("invalid policy should fallback to allkeys-lru, got %q", got)
	}
	if s := generateRandomSecret(22); len(s) != 22 {
		t.Fatalf("expected secret length 22, got %d", len(s))
	}
}

func TestPendingManagedMemberSummariesAndRemovalGuard(t *testing.T) {
	pgNode := &entity.DataNodes{
		Id:         8,
		EngineType: consts.DataEnginePG,
		Mode:       consts.DataModePrimaryReplica,
	}
	primaryDSN := "postgres://fndeck_apps:pass@10.7.107.102:5435/fndeck_apps?sslmode=disable"
	managed := []v1.ManagedMemberMeta{
		{Addr: "10.7.107.102:5435", Role: "writer", ContainerName: "fndeck-fndeck_apps", AgentNodeName: "140"},
		{Addr: "10.7.166.87:5436", Role: "reader", ContainerName: "fndeck-fndeck_apps-replica-5436", AgentNodeName: "243"},
	}

	// 从库尚未并入 ReadDsnCipher 时，摘要列表仍应展示“同步中”且允许移除，避免孤儿容器不可见
	summaries := extractMemberSummaries(pgNode, primaryDSN, "")
	summaries = appendPendingManagedMemberSummaries(pgNode, summaries, managed)
	if len(summaries) != 2 {
		t.Fatalf("期望主库+同步中从库共 2 个成员，实际=%d: %+v", len(summaries), summaries)
	}
	if summaries[1].Addr != "10.7.166.87:5436" || !summaries[1].Removable || !strings.Contains(summaries[1].RoleLabel, "同步中") {
		t.Fatalf("待并入从库摘要异常: %+v", summaries[1])
	}
	if !isPendingManagedMember(pgNode, primaryDSN, "10.7.166.87:5436", managed) {
		t.Fatalf("尚未写入 ReadDsnCipher 的托管从库应判定为 pending")
	}

	// 并入 ReadDsnCipher 后不应重复出现，且不再判定为 pending
	readDSN := "postgres://fndeck_apps:pass@10.7.166.87:5436/fndeck_apps?sslmode=disable"
	pgNode.ReadDsnCipher = "encrypted"
	joined := extractMemberSummaries(pgNode, primaryDSN, readDSN)
	joined = appendPendingManagedMemberSummaries(pgNode, joined, managed)
	if len(joined) != 2 {
		t.Fatalf("并入后成员数不应重复，期望 2，实际=%d: %+v", len(joined), joined)
	}
	if isPendingManagedMember(pgNode, primaryDSN, "10.7.166.87:5436", managed) {
		t.Fatalf("已写入 ReadDsnCipher 的托管从库不应再判定为 pending")
	}
}

func TestApplyManagedMemberEndpointUpdate(t *testing.T) {
	m := v1.ManagedMemberMeta{
		Host: "10.7.107.102",
		Port: 5435,
		Addr: "10.7.107.102:5435",
	}
	hostChanged, portChanged, err := applyManagedMemberEndpointUpdate(&m, "192.168.50.140", 5435)
	if err != nil {
		t.Fatalf("合法内网 IP 修改不应报错: %v", err)
	}
	if !hostChanged || portChanged {
		t.Fatalf("期望仅 host 变更，实际 hostChanged=%v portChanged=%v", hostChanged, portChanged)
	}
	if m.Host != "192.168.50.140" || m.Addr != "192.168.50.140:5435" {
		t.Fatalf("成员地址未同步更新: %+v", m)
	}

	if _, _, err = applyManagedMemberEndpointUpdate(&m, "192.168.50.140; rm -rf /", 0); err == nil {
		t.Fatalf("非法主机名必须拦截报错")
	}
}
