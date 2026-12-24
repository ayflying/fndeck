package billing

import (
	"context"
	"math"
	"testing"
	"time"
)

func almostEqual(a, b, eps float64) bool {
	return math.Abs(a-b) <= eps
}

func TestActiveTrackerConcurrentDeduplicationAndHourlySplit(t *testing.T) {
	ctx := context.Background()
	ApplyConfig(DefaultConfig())

	m := NewMeter()
	now := time.Date(2026, 12, 23, 18, 59, 40, 0, time.Local)
	m.active.nowFunc = func() time.Time { return now }

	meta := &AppOwnerMeta{
		AppID:       101,
		WorkspaceID: 10,
		OwnerUserID: 7,
		PoolID:      1,
		CPUCores:    1.0, // 1.0 vCPU
		MemoryMB:    512, // 0.5 GB
	}

	// 1. 4 条 WebSocket 并发连在同一容器（replicas=1）持续 60 秒，跨越 19:00 整点
	end1 := m.BeginAppActive(meta, 1) // 18:59:40
	now = now.Add(5 * time.Second)    // 18:59:45
	end2 := m.BeginAppActive(meta, 1)
	now = now.Add(5 * time.Second)    // 18:59:50
	end3 := m.BeginAppActive(meta, 1)
	end4 := m.BeginAppActive(meta, 1)

	// 中途后台 30s 切片刷盘（19:00:10），应将 18:59:40~19:00:00（20s）归 18 点桶、19:00:00~19:00:10（10s）归 19 点桶
	now = now.Add(20 * time.Second) // 19:00:10
	m.FlushActiveApps(ctx)

	h18 := time.Date(2026, 12, 23, 18, 0, 0, 0, time.Local)
	h19 := time.Date(2026, 12, 23, 19, 0, 0, 0, time.Local)

	findCompute := func(bucket time.Time) (vcpu, gbs float64) {
		for _, item := range m.SnapshotHourUsages(ctx, bucket) {
			if item.AppID == meta.AppID {
				return item.FnVCPUSec, item.FnGBs
			}
		}
		return 0, 0
	}

	if gotVCPU, gotGBs := findCompute(h18); !almostEqual(gotVCPU, 20.0, 1e-6) || !almostEqual(gotGBs, 10.0, 1e-6) {
		t.Fatalf("18点小时桶应为 20.0 vCPUs / 10.0 GBs，实际得到 %.6f / %.6f", gotVCPU, gotGBs)
	}
	if gotVCPU, gotGBs := findCompute(h19); !almostEqual(gotVCPU, 10.0, 1e-6) || !almostEqual(gotGBs, 5.0, 1e-6) {
		t.Fatalf("19点小时桶首次刷盘应为 10.0 vCPUs / 5.0 GBs，实际得到 %.6f / %.6f", gotVCPU, gotGBs)
	}

	// 陆续断开前 3 条连接，容器仍然处于活跃状态
	now = now.Add(10 * time.Second) // 19:00:20
	end1(ctx)
	end2(ctx)
	now = now.Add(10 * time.Second) // 19:00:30
	end3(ctx)

	// 最后 1 条连接在 19:00:40 断开（总并发窗口 60 秒）
	now = now.Add(10 * time.Second) // 19:00:40
	end4(ctx)
	// 幂等重复调用不应重复入账
	end4(ctx)

	if gotVCPU, gotGBs := findCompute(h18); !almostEqual(gotVCPU, 20.0, 1e-6) || !almostEqual(gotGBs, 10.0, 1e-6) {
		t.Fatalf("最终 18 点小时桶应保持 20.0 vCPUs / 10.0 GBs，实际得到 %.6f / %.6f", gotVCPU, gotGBs)
	}
	if gotVCPU, gotGBs := findCompute(h19); !almostEqual(gotVCPU, 40.0, 1e-6) || !almostEqual(gotGBs, 20.0, 1e-6) {
		t.Fatalf("最终 19 点小时桶应为 40.0 vCPUs / 20.0 GBs，实际得到 %.6f / %.6f", gotVCPU, gotGBs)
	}
}

func TestActiveTrackerMultiReplicaEffectiveCap(t *testing.T) {
	ctx := context.Background()
	ApplyConfig(DefaultConfig())

	m := NewMeter()
	now := time.Date(2026, 12, 23, 15, 0, 0, 0, time.Local)
	m.active.nowFunc = func() time.Time { return now }

	meta := &AppOwnerMeta{
		AppID:       202,
		WorkspaceID: 10,
		OwnerUserID: 7,
		PoolID:      1,
		MemoryMB:    1024, // 1.0 GB
	}

	// 上报 2 副本但仅有 1 条在途请求，有效副本数应封顶为 1（避免缩容残留多扣）
	end1 := m.BeginAppActive(meta, 2)
	now = now.Add(10 * time.Second) // 10s * 1 replica * 1 GB = 10 GBs

	// 第 2 条并发进入，有效副本数切为 2
	end2 := m.BeginAppActive(meta, 2)
	now = now.Add(10 * time.Second) // 10s * 2 replicas * 1 GB = 20 GBs

	// 第 1 条退出，回到 1 条并发，有效副本数降回 1
	end1(ctx)
	now = now.Add(10 * time.Second) // 10s * 1 replica * 1 GB = 10 GBs
	end2(ctx)

	h15 := time.Date(2026, 12, 23, 15, 0, 0, 0, time.Local)
	var total float64
	for _, item := range m.SnapshotHourUsages(ctx, h15) {
		if item.AppID == meta.AppID {
			total = item.FnGBs
		}
	}
	if !almostEqual(total, 40.0, 1e-6) {
		t.Fatalf("多副本封顶场景合计应为 40.0 GBs，实际得到 %.6f", total)
	}
}
