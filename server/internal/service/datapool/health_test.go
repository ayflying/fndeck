package datapool

import (
	"testing"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

func TestActiveProvisionTracking(t *testing.T) {
	const testNodeID int64 = 999881
	if isActiveProvisionRunning(testNodeID) {
		t.Fatalf("初始状态下不应存在活跃部署计数")
	}
	rel1 := acquireActiveProvision(testNodeID)
	rel2 := acquireActiveProvision(testNodeID)
	if !isActiveProvisionRunning(testNodeID) {
		t.Fatalf("登记后应返回活跃状态")
	}
	// 重复调用同一个 release 闭包应幂等，不影响另一个引用计数
	rel1()
	rel1()
	if !isActiveProvisionRunning(testNodeID) {
		t.Fatalf("仍有一个引用未释放时应保持活跃")
	}
	rel2()
	if isActiveProvisionRunning(testNodeID) {
		t.Fatalf("全部引用释放后应恢复非活跃")
	}
}

func TestIsInitWaitingError(t *testing.T) {
	cases := []struct {
		msg  string
		want bool
	}{
		{"容器已启动，正在等待初始化就绪...", true},
		{"托管容器正在后台初始化，就绪后自动并入集群", true},
		{"正在等待数据库初始化就绪（已耗时 24s）...", true},
		{"connection refused", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isInitWaitingError(tc.msg); got != tc.want {
			t.Fatalf("isInitWaitingError(%q) = %v, want %v", tc.msg, got, tc.want)
		}
	}
}

func TestIsDetailMembersHealthy(t *testing.T) {
	pgStandalone := &entity.DataNodes{EngineType: consts.DataEnginePG, Mode: consts.DataModeStandalone}
	if !isDetailMembersHealthy(pgStandalone, []v1.DataNodeMemberDetail{{Role: "writer", Status: consts.NodeStatusOnline}}) {
		t.Fatalf("PG 单机主库在线应判定健康")
	}
	if isDetailMembersHealthy(pgStandalone, []v1.DataNodeMemberDetail{{Role: "writer", Status: consts.NodeStatusOffline}}) {
		t.Fatalf("PG 单机主库离线不应判定健康")
	}

	pgReplica := &entity.DataNodes{
		EngineType:    consts.DataEnginePG,
		Mode:          consts.DataModePrimaryReplica,
		ReadDsnCipher: "encrypted-read-dsn",
	}
	if isDetailMembersHealthy(pgReplica, []v1.DataNodeMemberDetail{
		{Role: "writer", Status: consts.NodeStatusOnline},
		{Role: "reader", Status: consts.NodeStatusOffline},
	}) {
		t.Fatalf("PG 读写分离从库离线时不应判定整体完全健康")
	}
	if !isDetailMembersHealthy(pgReplica, []v1.DataNodeMemberDetail{
		{Role: "writer", Status: consts.NodeStatusOnline},
		{Role: "reader", Status: consts.NodeStatusOnline},
	}) {
		t.Fatalf("PG 读写分离主从均在线应判定健康")
	}

	redisCluster := &entity.DataNodes{EngineType: consts.DataEngineRedis, Mode: consts.DataModeCluster}
	if isDetailMembersHealthy(redisCluster, []v1.DataNodeMemberDetail{{Role: "master", Status: consts.NodeStatusOnline, Slots: ""}}) {
		t.Fatalf("Redis Cluster 尚未分槽时不应判定健康")
	}
	if !isDetailMembersHealthy(redisCluster, []v1.DataNodeMemberDetail{{Role: "master", Status: consts.NodeStatusOnline, Slots: "0-5460"}}) {
		t.Fatalf("Redis Cluster 主分片持槽在线应判定健康")
	}

	redisSentinel := &entity.DataNodes{EngineType: consts.DataEngineRedis, Mode: consts.DataModeSentinel}
	if isDetailMembersHealthy(redisSentinel, []v1.DataNodeMemberDetail{{Role: "sentinel", Status: consts.NodeStatusOnline}}) {
		t.Fatalf("Redis Sentinel 仅有哨兵在线而无 master 时不应判定健康")
	}
	if !isDetailMembersHealthy(redisSentinel, []v1.DataNodeMemberDetail{
		{Role: "sentinel", Status: consts.NodeStatusOnline},
		{Role: "master", Status: consts.NodeStatusOnline},
	}) {
		t.Fatalf("Redis Sentinel 哨兵与主节点均在线应判定健康")
	}
}

func TestFinalizeStuckProvisionTaskAndMergeVersions(t *testing.T) {
	extra := &nodeExtra{
		ProvisionTask: &v1.DataNodeProvisionTask{
			Action:   "provision_node",
			Status:   "running",
			Progress: 60,
			Stage:    "容器已运行，正在等待数据库初始化就绪...",
		},
	}
	if !finalizeStuckProvisionTask(extra, "巡检确认节点已就绪上线", "自动恢复在线") {
		t.Fatalf("running 状态任务应被收尾")
	}
	if extra.ProvisionTask.Status != "succeeded" || extra.ProvisionTask.Progress != 100 || extra.ProvisionTask.FinishedAt == "" {
		t.Fatalf("收尾后的 ProvisionTask 字段异常: %+v", extra.ProvisionTask)
	}
	if finalizeStuckProvisionTask(extra, "重复收尾", "") {
		t.Fatalf("已 succeeded 的任务不应重复变更")
	}

	if !mergeDetectedVersions(extra, "PostgreSQL 19.0", map[string]string{"10.200.20.1:5435": "PostgreSQL 19.0"}) {
		t.Fatalf("首次合并版本号应返回 changed=true")
	}
	if mergeDetectedVersions(extra, "PostgreSQL 19.0", map[string]string{"10.200.20.1:5435": "PostgreSQL 19.0"}) {
		t.Fatalf("相同版本号重复合并不应返回 changed=true")
	}
}
