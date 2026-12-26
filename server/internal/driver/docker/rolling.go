package docker

import (
	"context"
	"fmt"
	"sync"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// appDeployLock 返回指定应用专属的串行发版互斥锁，防止同一应用并发触发多次滚动更新互相踩踏副本状态。
func (d *Driver) appDeployLock(appID int64) *sync.Mutex {
	d.deployLocksMu.Lock()
	defer d.deployLocksMu.Unlock()
	if d.deployLocks == nil {
		d.deployLocks = make(map[int64]*sync.Mutex)
	}
	lk, ok := d.deployLocks[appID]
	if !ok {
		lk = &sync.Mutex{}
		d.deployLocks[appID] = lk
	}
	return lk
}

// rollingUpdateApp 执行严格“先启新、健康就绪再停旧”的不停机滚动更新（maxSurge=1, maxUnavailable=0）：
//  1. 绝不在新副本健康就绪前覆写旧版 spec/codeDir/depsDir，也不提前停止旧副本；
//  2. 若当前已有旧副本正在运行（即使 MinScale=0），至少启动对等数量（上限 MaxScale）的新副本并全部通过健康探针后，才逐个停用旧副本；
//  3. 多实例采用逐个滚动替换：起 1 个新副本并健康就绪 → 立即切入活跃流量池 → 立即排空/下线 1 个旧副本释放内存与端口 → 继续下一个，
//     避免单机同时翻倍所有容器导致 OOM；
//  4. 若第 1 个（金丝雀）新副本启动失败，清理该失败容器并 100% 保留原有全部旧副本继续对外服务，零停机、零污染。
func (d *Driver) rollingUpdateApp(
	ctx context.Context,
	spec tunnel.ReleaseSpec,
	imageRef, codeDir, depsDir string,
) (status string, readyReplicas int, summary string, err error) {
	lk := d.appDeployLock(spec.AppID)
	lk.Lock()
	defer lk.Unlock()

	// 1. 仅读取当前状态快照，绝不提前覆写旧 spec
	d.mu.Lock()
	existing := d.apps[spec.AppID]
	createdFresh := false
	if existing == nil {
		existing = &managedApp{
			spec:     spec,
			imageRef: imageRef,
			codeDir:  codeDir,
			depsDir:  depsDir,
		}
		d.apps[spec.AppID] = existing
		createdFresh = true
	}
	var (
		oldRunning []*managedReplica
		oldCold    []*managedReplica
	)
	for _, r := range existing.replicas {
		if r == nil || r.draining {
			continue
		}
		if r.running {
			oldRunning = append(oldRunning, r)
		} else {
			oldCold = append(oldCold, r)
		}
	}
	d.mu.Unlock()

	maxScale := spec.MaxScale
	if maxScale <= 0 {
		maxScale = 1
	}
	// 核心保护：哪怕 MinScale=0，只要当前已有旧容器在承接线上流量，更新时也必须先拉起健康新容器再停旧容器，严禁直接把在线服务降成冷备导致停机
	targetStart := spec.MinScale
	if len(oldRunning) > targetStart {
		targetStart = len(oldRunning)
	}
	if targetStart > maxScale {
		targetStart = maxScale
	}
	if targetStart < 0 {
		targetStart = 0
	}

	// 场景 A：当前无任何在跑旧副本且 MinScale=0（纯休眠应用更新），预建 1 个冷备壳后替换旧冷备壳
	if targetStart == 0 {
		coldRep, spawnErr := d.spawnReplicaForSpec(ctx, existing, spec, imageRef, codeDir, depsDir, false, false)
		if spawnErr != nil {
			if createdFresh {
				d.mu.Lock()
				if d.apps[spec.AppID] == existing && len(existing.replicas) == 0 {
					delete(d.apps, spec.AppID)
				}
				d.mu.Unlock()
			}
			return "", 0, "", spawnErr
		}
		d.mu.Lock()
		existing.spec = spec
		existing.imageRef = imageRef
		existing.codeDir = codeDir
		existing.depsDir = depsDir
		existing.replicas = append(existing.replicas, coldRep)
		d.mu.Unlock()

		d.drainAndRemoveReplicas(spec.AppID, oldCold, spec.DrainGraceSec)
		return consts.AppStatusSleeping, 0, "已预建冷备副本并替换休眠版本", nil
	}

	// 场景 B：有在跑旧副本或 MinScale >= 1 —— 严格逐个滚动更新（先起 1 个新副本就绪 → 再排空 1 个旧副本）
	retiredRunning := 0
	startedNew := make([]*managedReplica, 0, targetStart)
	for i := 0; i < targetStart; i++ {
		newRep, spawnErr := d.spawnReplicaForSpec(ctx, existing, spec, imageRef, codeDir, depsDir, true, false)
		if spawnErr != nil {
			if i == 0 {
				// 金丝雀首副本启动失败：旧副本与旧 spec 100% 保持原样继续服务
				if createdFresh {
					d.mu.Lock()
					if d.apps[spec.AppID] == existing && len(existing.replicas) == 0 {
						delete(d.apps, spec.AppID)
					}
					d.mu.Unlock()
				}
				return "", 0, "", spawnErr
			}
			// 已有部分新副本健康上线，保留当前已就绪副本与剩余旧副本不打挂线上，返回清晰错误提示
			return consts.AppStatusRunning, len(startedNew), "", fmt.Errorf(
				"多实例滚动更新第 %d/%d 个副本启动失败（已保留 %d 个已就绪新副本与未下线旧副本保障不停机）：%w",
				i+1, targetStart, len(startedNew), spawnErr,
			)
		}

		// 新副本已通过健康探针，立即原子切入活跃列表承接新流量
		d.mu.Lock()
		existing.replicas = append(existing.replicas, newRep)
		startedNew = append(startedNew, newRep)
		// 若为最后一个目标新副本，在释放锁前一次性提交新 spec 元数据
		if i == targetStart-1 {
			existing.spec = spec
			existing.imageRef = imageRef
			existing.codeDir = codeDir
			existing.depsDir = depsDir
		}
		d.mu.Unlock()

		// 紧接着配对优雅排空 1 个旧运行副本（无活跃连接则同步停机释放内存，有在途长连接则后台宽限排空）
		if retiredRunning < len(oldRunning) {
			d.drainOneReplica(spec.AppID, oldRunning[retiredRunning], spec.DrainGraceSec)
			retiredRunning++
		}
	}

	// 若本次滚动伴随缩容（oldRunning 数量 > targetStart）或残留旧冷备壳，统一排空清理剩余旧副本
	remainingOld := make([]*managedReplica, 0, (len(oldRunning)-retiredRunning)+len(oldCold))
	if retiredRunning < len(oldRunning) {
		remainingOld = append(remainingOld, oldRunning[retiredRunning:]...)
	}
	remainingOld = append(remainingOld, oldCold...)
	if len(remainingOld) > 0 {
		d.drainAndRemoveReplicas(spec.AppID, remainingOld, spec.DrainGraceSec)
	}

	// 兼容从单容器旧版平滑升级：确认新版本就绪后再清理历史单容器名 fndeck-app-<id>
	_ = d.removeContainer(ctx, fmt.Sprintf("fndeck-app-%d", spec.AppID))

	msg := fmt.Sprintf("已完成零停机滚动更新（新就绪副本=%d，平滑替换旧运行副本=%d）", len(startedNew), len(oldRunning))
	return consts.AppStatusRunning, len(startedNew), msg, nil
}
