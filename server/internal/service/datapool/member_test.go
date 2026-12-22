package datapool

import (
	"strings"
	"testing"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

func TestSanitizeMemberHost(t *testing.T) {
	if h, err := sanitizeMemberHost(" 192.168.50.243 "); err != nil || h != "192.168.50.243" {
		t.Fatalf("合法 IP 校验失败: host=%q err=%v", h, err)
	}
	for _, bad := range []string{"", "127.0.0.1", "localhost", "192.168.1.1; rm -rf /", "a\"b"} {
		if _, err := sanitizeMemberHost(bad); err == nil {
			t.Fatalf("非法主机 %q 理应被拒绝", bad)
		}
	}
}

func TestParsePGConnectionDSNAndReplicaCompose(t *testing.T) {
	dsn := "postgres://fndeck_apps:Secret123@10.7.122.184:5435/fndeck_apps?sslmode=disable"
	pg, err := parsePGConnectionDSN(dsn)
	if err != nil {
		t.Fatalf("解析 PG DSN 失败: %v", err)
	}
	if pg.Host != "10.7.122.184" || pg.Port != 5435 || pg.User != "fndeck_apps" || pg.Password != "Secret123" || pg.DBName != "fndeck_apps" {
		t.Fatalf("PG DSN 解析结果异常: %+v", pg)
	}

	res, err := buildPGReplicaCompose(&entity.DataNodes{
		Id:         1,
		Name:       "pg-main",
		EngineType: consts.DataEnginePG,
	}, dsn, "192.168.50.243", 5436, "", "")
	if err != nil {
		t.Fatalf("生成 PG 从库编排失败: %v", err)
	}
	for _, want := range []string{
		`fndeck-fndeck_apps-replica:`,
		`image: postgres:19-alpine`,
		`container_name: fndeck-fndeck_apps-replica`,
		`PGPASSWORD: "Secret123"`,
		`PGDATA: /var/lib/postgresql/19/docker`,
		`"5436:5432"`,
		`pg_basebackup -h 10.7.122.184 -p 5435 -U fndeck_apps -D /var/lib/postgresql/19/docker -Fp --compress=server-gzip -Xs -c fast -P -R`,
		`standby.signal`,
		`hot_standby=on`,
		`:` + `/var/lib/postgresql`,
	} {
		if !strings.Contains(res.ComposeYaml, want) {
			t.Fatalf("PG 从库编排缺少关键配置 %q:\n%s", want, res.ComposeYaml)
		}
	}
	if strings.Contains(res.ComposeYaml, "$") {
		t.Fatalf("PG 从库编排不应包含易受 Compose 面板转义影响的 $ 符号:\n%s", res.ComposeYaml)
	}

	// 指定同局域网主库复制内网 IP 时，应替换 pg_basebackup 连接地址并沿用主库端口
	resLan, err := buildPGReplicaCompose(&entity.DataNodes{
		Id:         1,
		Name:       "pg-main",
		EngineType: consts.DataEnginePG,
	}, dsn, "10.7.166.87", 5436, "", "192.168.50.140")
	if err != nil {
		t.Fatalf("指定主库内网复制 IP 生成编排失败: %v", err)
	}
	if !strings.Contains(resLan.ComposeYaml, "pg_basebackup -h 192.168.50.140 -p 5435 ") {
		t.Fatalf("未替换为主库内网复制 IP:\n%s", resLan.ComposeYaml)
	}
}

func TestBuildRedisClusterMemberComposeAndAppendUnique(t *testing.T) {
	seedDSN := "redis://:ClusterPass99@10.7.122.184:6380/0"
	res, err := buildRedisClusterMemberCompose(&entity.DataNodes{
		Id:         2,
		Name:       "redis-kv-01",
		EngineType: consts.DataEngineRedis,
		Mode:       consts.DataModeCluster,
	}, seedDSN, "192.168.50.243", 6380, "master", 512, "")
	if err != nil {
		t.Fatalf("生成 Redis Cluster 成员编排失败: %v", err)
	}
	for _, want := range []string{
		`"6380:6380"`,
		`"16380:16380"`,
		`--cluster-enabled`,
		`--cluster-announce-ip`,
		`"192.168.50.243"`,
		`"ClusterPass99"`,
		`--masterauth`,
	} {
		if !strings.Contains(res.ComposeYaml, want) {
			t.Fatalf("Redis Cluster 编排缺少关键配置 %q:\n%s", want, res.ComposeYaml)
		}
	}

	newItem := formatRedisMemberURI("", "ClusterPass99", "192.168.50.243", 6380, false)
	merged, cnt := appendUniqueRedisDSN(seedDSN, newItem, true)
	if cnt != 2 {
		t.Fatalf("期望合并后节点数为 2，实际 %d: %s", cnt, merged)
	}
	if strings.Contains(merged, "/0") {
		t.Fatalf("Cluster 合并连接串不应保留 /0: %s", merged)
	}
	// 重复追加同一节点应去重
	merged2, cnt2 := appendUniqueRedisDSN(merged, newItem, true)
	if cnt2 != 2 || merged2 != merged {
		t.Fatalf("重复追加未正确去重: cnt=%d merged=%s", cnt2, merged2)
	}
}

func TestParseRedisClusterNodesAndLeastReplicatedMaster(t *testing.T) {
	raw := strings.Join([]string{
		"aaa111 10.7.122.184:6380@16380 myself,master - 0 1700000000 1 connected 0-5460",
		"bbb222 192.168.50.243:6380@16380 master - 0 1700000000 2 connected 5461-10922",
		"ccc333 192.168.50.140:6380@16380 master - 0 1700000000 3 connected 10923-16383",
		"ddd444 192.168.50.244:6380@16380 slave aaa111 0 1700000000 4 connected",
	}, "\n")

	nodes := parseRedisClusterNodes(raw)
	if len(nodes) != 4 {
		t.Fatalf("期望解析 4 个集群节点，实际 %d", len(nodes))
	}
	masters := make([]clusterNodeSummary, 0)
	replicaCounts := make(map[string]int)
	totalSlots := 0
	for _, n := range nodes {
		if n.IsMaster {
			masters = append(masters, n)
			totalSlots += n.Slots
		} else {
			replicaCounts[n.MasterID]++
		}
	}
	if totalSlots != 16384 {
		t.Fatalf("期望总槽位 16384，实际 %d", totalSlots)
	}
	picked := pickLeastReplicatedMaster(masters, replicaCounts, "192.168.50.245:6380")
	if picked == nil || picked.ID == "aaa111" {
		t.Fatalf("应避开已有从副本的 aaa111，实际选中: %+v", picked)
	}
}
