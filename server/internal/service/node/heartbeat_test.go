package node

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ayflying/fndeck/server/internal/tunnel"
)

func TestHeartbeatCoordinatorSingleFlightAndCoalesce(t *testing.T) {
	var (
		inFlightCount atomic.Int32
		maxConcurrent atomic.Int32
		writeCalls    atomic.Int32
		mu            sync.Mutex
		seenCPU       []float64
		firstEntered  = make(chan struct{})
		releaseFirst  = make(chan struct{})
	)

	coord := &heartbeatCoordinator{
		slots:        make(map[string]*nodeWriteSlot),
		minInterval:  func() time.Duration { return 0 },
		writeTimeout: func() time.Duration { return 2 * time.Second },
		persist: func(_ context.Context, _ string, ev nodeWriteEvent, _ bool) (bool, bool, error) {
			cur := inFlightCount.Add(1)
			defer inFlightCount.Add(-1)
			for {
				prev := maxConcurrent.Load()
				if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			call := writeCalls.Add(1)
			if call == 1 {
				close(firstEntered)
				<-releaseFirst
			}
			mu.Lock()
			if v, ok := ev.hb.Metrics["cpu_percent"].(float64); ok {
				seenCPU = append(seenCPU, v)
			}
			mu.Unlock()
			return true, true, nil
		},
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		coord.SubmitHeartbeat("node-1", tunnel.HeartbeatPayload{
			Arch:    "amd64",
			Metrics: map[string]any{"cpu_percent": 10.0},
		})
	}()

	<-firstEntered
	// 第一条写库在途时并发涌入多条心跳，应立刻返回且只合并保留最新一帧（cpu=40）
	coord.SubmitHeartbeat("node-1", tunnel.HeartbeatPayload{Arch: "amd64", Metrics: map[string]any{"cpu_percent": 20.0}})
	coord.SubmitHeartbeat("node-1", tunnel.HeartbeatPayload{Arch: "amd64", Metrics: map[string]any{"cpu_percent": 30.0}})
	coord.SubmitHeartbeat("node-1", tunnel.HeartbeatPayload{Arch: "amd64", Metrics: map[string]any{"cpu_percent": 40.0}})

	close(releaseFirst)
	wg.Wait()

	if got := maxConcurrent.Load(); got != 1 {
		t.Fatalf("同一节点最大并发写库数 = %d，期望严格为 1", got)
	}
	if got := writeCalls.Load(); got != 2 {
		t.Fatalf("写库次数 = %d，期望 2（首帧 + 合并后的最新一帧）", got)
	}
	if len(seenCPU) != 2 || seenCPU[0] != 10.0 || seenCPU[1] != 40.0 {
		t.Fatalf("落库指标序列 = %v，期望 [10 40]", seenCPU)
	}
}

func TestHeartbeatCoordinatorThrottleAndForceTransitions(t *testing.T) {
	var (
		writeCalls   atomic.Int32
		histCalls    atomic.Int32
		clearChecked []bool
	)
	coord := &heartbeatCoordinator{
		slots:        make(map[string]*nodeWriteSlot),
		minInterval:  func() time.Duration { return 30 * time.Second },
		writeTimeout: func() time.Duration { return time.Second },
		recordHist: func(_ string, _ int64, _ map[string]any) {
			histCalls.Add(1)
		},
		persist: func(_ context.Context, _ string, _ nodeWriteEvent, needClear bool) (bool, bool, error) {
			writeCalls.Add(1)
			clearChecked = append(clearChecked, needClear)
			return true, needClear, nil
		},
	}

	// 1. 建连空心跳：首次上线强制落库，并触发一次 bootstrap token 清理
	coord.SubmitHeartbeat("node-2", tunnel.HeartbeatPayload{})
	// 2. 紧跟首帧真实指标：指标从无到有，强制落库，不再重复清理 bootstrap token
	coord.SubmitHeartbeat("node-2", tunnel.HeartbeatPayload{Arch: "amd64", Metrics: map[string]any{"cpu_percent": 15.0}})
	// 3. 稳态连续心跳：落在 30s 节流窗口内，跳过 PG 写库，但 resourcehistory 仍继续记录
	coord.SubmitHeartbeat("node-2", tunnel.HeartbeatPayload{Arch: "amd64", Metrics: map[string]any{"cpu_percent": 16.0}})
	coord.SubmitHeartbeat("node-2", tunnel.HeartbeatPayload{Arch: "amd64", Metrics: map[string]any{"cpu_percent": 17.0}})

	if got := writeCalls.Load(); got != 2 {
		t.Fatalf("写库次数 = %d，期望 2（建连 + 首帧指标）", got)
	}
	if got := histCalls.Load(); got != 3 {
		t.Fatalf("历史采样次数 = %d，期望 3（节流不影响历史采样）", got)
	}
	if len(clearChecked) != 2 || !clearChecked[0] || clearChecked[1] {
		t.Fatalf("bootstrap 令牌清理标记 = %v，期望 [true false]", clearChecked)
	}

	// 4. 重置令牌后应重新武装清理标记，下一次有效写库（离线后重连）再次执行清理
	coord.MarkBootstrapPending("node-2")
	coord.SubmitOffline("node-2")
	coord.SubmitHeartbeat("node-2", tunnel.HeartbeatPayload{Arch: "amd64", Metrics: map[string]any{"cpu_percent": 18.0}})
	if len(clearChecked) != 4 || clearChecked[2] || !clearChecked[3] {
		t.Fatalf("重置令牌后清理标记 = %v，期望 [true false false true]", clearChecked)
	}
}

func TestHeartbeatCoordinatorOfflineOverridesPendingHeartbeat(t *testing.T) {
	var (
		mu           sync.Mutex
		kinds        []nodeWriteKind
		firstEntered = make(chan struct{})
		releaseFirst = make(chan struct{})
	)
	coord := &heartbeatCoordinator{
		slots:        make(map[string]*nodeWriteSlot),
		minInterval:  func() time.Duration { return 0 },
		writeTimeout: func() time.Duration { return time.Second },
		persist: func(_ context.Context, _ string, ev nodeWriteEvent, _ bool) (bool, bool, error) {
			mu.Lock()
			kinds = append(kinds, ev.kind)
			idx := len(kinds)
			mu.Unlock()
			if idx == 1 {
				close(firstEntered)
				<-releaseFirst
			}
			return true, true, nil
		},
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		coord.SubmitHeartbeat("node-3", tunnel.HeartbeatPayload{Arch: "amd64"})
	}()

	<-firstEntered
	coord.SubmitHeartbeat("node-3", tunnel.HeartbeatPayload{Arch: "amd64", Metrics: map[string]any{"cpu_percent": 22.0}})
	// 节点突然断开：离线事件应覆盖排队中的心跳，最终落库状态为 offline
	coord.SubmitOffline("node-3")
	close(releaseFirst)
	wg.Wait()

	if len(kinds) != 2 || kinds[0] != nodeWriteHeartbeat || kinds[1] != nodeWriteOffline {
		t.Fatalf("写库事件顺序 = %v，期望 [heartbeat offline]", kinds)
	}
}

func TestHeartbeatCoordinatorStopsSpinningAfterDBError(t *testing.T) {
	var (
		calls        atomic.Int32
		firstEntered = make(chan struct{})
		releaseFirst = make(chan struct{})
	)
	coord := &heartbeatCoordinator{
		slots:        make(map[string]*nodeWriteSlot),
		minInterval:  func() time.Duration { return 0 },
		writeTimeout: func() time.Duration { return time.Second },
		persist: func(_ context.Context, _ string, _ nodeWriteEvent, _ bool) (bool, bool, error) {
			if calls.Add(1) == 1 {
				close(firstEntered)
				<-releaseFirst
			}
			return false, false, errors.New("db timeout")
		},
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		coord.SubmitHeartbeat("node-4", tunnel.HeartbeatPayload{Arch: "amd64"})
	}()
	<-firstEntered
	coord.SubmitHeartbeat("node-4", tunnel.HeartbeatPayload{Arch: "amd64", Metrics: map[string]any{"cpu_percent": 50.0}})
	close(releaseFirst)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("写库超时失败后不应立刻重放排队心跳，实际调用次数 = %d，期望 1", got)
	}
}
