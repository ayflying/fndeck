package errfmt

import (
	"strings"
	"testing"
)

func TestFriendlyDockerPortConflict(t *testing.T) {
	raw := `通知算力节点 node-2bf0580ced8f899a 启动数据容器 fndeck-redis-kv-03 失败（若提示未知指令请先更新该节点的 fndeck-agent 至最新版）: Agent 执行失败：启动托管数据容器 fndeck-redis-kv-03 失败: 启动 Docker 容器失败 (status=500): {"message":"failed to set up container networking: driver failed programming external connectivity on endpoint fndeck-redis-kv-03 (4467881a1b0a90d50c2217be716b56ece32c84ea0feaf05f9816ae50d8b9bc64): Bind for 0.0.0.0:6380 failed: port is already allocate`
	got := FriendlyText(raw)
	if !strings.Contains(got, "6380") || !strings.Contains(got, "已被") {
		t.Fatalf("expected clear Chinese port conflict message, got: %s", got)
	}
	if strings.Contains(got, "failed to set up container networking") || strings.Contains(got, `{"message"`) {
		t.Fatalf("should not leak raw English Docker JSON, got: %s", got)
	}
}

func TestFriendlyCommonErrors(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"dial tcp 10.7.122.184:16380: connect: connection refused", "10.7.122.184:16380 连接被拒绝"},
		{"dial tcp 10.200.20.1:6380: connect: no route to host", "无法路由到目标地址 10.200.20.1:6380"},
		{"dial tcp 10.7.166.87:6380: i/o timeout", "连接 10.7.166.87:6380 超时"},
		{"WRONGPASS invalid username-password pair", "Redis 密码认证失败"},
		{"ERR I tried hard but I can't forget myself", "Redis 节点不允许移除自身"},
		{"pq: password authentication failed for user \"fndeck\"", "PostgreSQL 账号或密码认证失败"},
		{"x509: certificate signed by unknown authority", "TLS/HTTPS 证书校验失败"},
		{"The Slug field is required", "必填参数「Slug」不能为空"},
		{"The slug value `Tanklet` must be in regex of: ^[a-z0-9][a-z0-9-]*[a-z0-9]$", "参数「slug」格式不符合要求（标识仅支持小写字母、数字和短横线）"},
		{"The mode value `static` is not in acceptable range: code,image", "参数「mode」取值不在允许范围内"},
		{"扫描 Redis KV 失败: redis: cluster has no nodes", "Redis 集群暂无可用主节点或尚未完成 16384 槽位分配"},
		{"CLUSTERDOWN Hash slot not served", "Redis 分片集群当前不可用"},
		{"该计算池下仍有 2 台计算节点，请先迁移或移除后再删除", "该计算池下仍有 2 台计算节点"},
	}
	for _, tc := range cases {
		got := FriendlyText(tc.raw)
		if !strings.Contains(got, tc.want) {
			t.Errorf("FriendlyText(%q) = %q, want substring %q", tc.raw, got, tc.want)
		}
	}
}
