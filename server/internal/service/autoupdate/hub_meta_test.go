package autoupdate

import (
	"testing"
	"time"
)

func TestHubMetaOverlayAndLatestVersionElection(t *testing.T) {
	t.Cleanup(func() {
		ApplyHubNodesMeta(nil)
		SetHubDraining(false)
	})

	ApplyHubNodesMeta(map[string]HubNodeMeta{
		"http://10.7.122.184:18000/": {
			DisplayHostname: "fnos-hub-01",
			Region:          "cn-home",
			Note:            "飞牛主控",
			Draining:        true,
		},
	})

	t1 := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(30 * time.Minute)

	instOld := HubInstanceInfo{
		ID:        "http://10.7.122.184:18000",
		Hostname:  "a1b2c3d4",
		Version:   "0.5.1",
		Commit:    "6759826",
		Online:    true,
		StartedAt: t1.Format(time.RFC3339),
	}
	instNew := HubInstanceInfo{
		ID:        "http://10.7.122.185:18000",
		Hostname:  "e5f6g7h8",
		Version:   "0.5.1",
		Commit:    "c606e6b",
		Online:    true,
		StartedAt: t2.Format(time.RFC3339),
	}

	_, _, sum := evaluateHubConsensus(
		instOld,
		[]HubInstanceInfo{instOld, instNew},
		[]HubInstanceInfo{instOld, instNew},
		2,
		t2.Add(time.Minute),
		time.Time{},
		20*time.Second,
	)

	if sum.LatestVersion != "0.5.1" || sum.LatestCommit != "c606e6b" {
		t.Fatalf("期望最新基准为 0.5.1/c606e6b，实际为 %s/%s", sum.LatestVersion, sum.LatestCommit)
	}
	if len(sum.Instances) != 2 {
		t.Fatalf("期望返回 2 台 Hub 实例，实际 %d", len(sum.Instances))
	}

	byID := map[string]HubInstanceInfo{}
	for _, it := range sum.Instances {
		byID[it.ID] = it
	}
	gotOld := byID["http://10.7.122.184:18000"]
	if gotOld.Hostname != "fnos-hub-01" || gotOld.SystemHostname != "a1b2c3d4" {
		t.Fatalf("自定义主机名叠加异常：hostname=%q system=%q", gotOld.Hostname, gotOld.SystemHostname)
	}
	if gotOld.Region != "cn-home" || gotOld.Note != "飞牛主控" || !gotOld.Draining {
		t.Fatalf("元数据叠加异常：%+v", gotOld)
	}
	if !gotOld.UpdateAvailable {
		t.Fatalf("旧 Commit Hub 应标记 UpdateAvailable=true")
	}

	gotNew := byID["http://10.7.122.185:18000"]
	if gotNew.UpdateAvailable {
		t.Fatalf("最新 Commit Hub 应标记 UpdateAvailable=false")
	}
}

func TestHubAdminAndShutdownDrainingIndependence(t *testing.T) {
	t.Cleanup(func() {
		ApplyHubNodesMeta(nil)
		SetHubDraining(false)
	})

	selfID := NormalizeHubID(currentHubInstanceID())
	ApplyHubNodesMeta(map[string]HubNodeMeta{
		selfID: {Draining: true},
	})
	if !IsHubDraining() {
		t.Fatalf("管理员排空后 IsHubDraining 应为 true")
	}

	// 停机排空与管理员排空互不覆盖
	SetHubDraining(true)
	ApplyHubNodesMeta(map[string]HubNodeMeta{
		selfID: {Draining: false},
	})
	if !IsHubDraining() {
		t.Fatalf("停机排空生效期间，取消管理员排空不应解除停机保护")
	}

	SetHubDraining(false)
	if IsHubDraining() {
		t.Fatalf("两类排空均解除后 IsHubDraining 应恢复 false")
	}
}
