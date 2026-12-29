package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	defaultDrainGraceSec = 30
	minDrainGraceSec     = 5
	maxDrainGraceSec     = 300
)

// calcContainerPidsLimit 按应用内存与 CPU 档位自适应计算 PidsLimit，兼顾防 Fork 炸弹与高配多线程/多进程容器需求。
func calcContainerPidsLimit(memoryMB int, cpuCores float64) int64 {
	switch {
	case memoryMB >= 4096:
		return 2048
	case memoryMB >= 2048 || cpuCores >= 4.0:
		return 1024
	case memoryMB >= 1024 || cpuCores >= 2.0:
		return 512
	default:
		return 256
	}
}

func instanceOrderKey(id string) int {
	if strings.HasPrefix(id, "r") {
		if n, err := strconv.Atoi(id[1:]); err == nil {
			return n
		}
	}
	return 1<<30 - 1
}

// managedReplica 表示纯 Docker 节点上单个应用容器副本的运行态，支撑单机 0→N 自动弹缩与零停机滚动更新。
type managedReplica struct {
	instanceID    string      // r0 / r1 / ...
	containerName string      // fndeck-app-<appID>-v<ver>-r<seq>（带版本与序号避免滚动发版命名冲突）
	releaseID     int64
	hostPort      int         // 主端口对应的宿主机本地回环端口（仅绑定 127.0.0.1，用于兜底流量、健康探针与 /__drain）
	portMap       map[int]int // 容器端口 -> 宿主机本地回环端口映射（支持单容器多端口路径转发）
	running       bool
	draining      bool
	lastActiveAt  time.Time
	activeConns   atomic.Int64
}

// resolveHostPort 根据代理头中的目标容器端口解析对应宿主机本地端口；未指定或未映射时回落主端口。
func (r *managedReplica) resolveHostPort(targetContainerPort int) int {
	if targetContainerPort > 0 && len(r.portMap) > 0 {
		if hp, ok := r.portMap[targetContainerPort]; ok && hp > 0 {
			return hp
		}
	}
	return r.hostPort
}

func (r *managedReplica) runtimeInfo() tunnel.ReplicaRuntimeInfo {
	return tunnel.ReplicaRuntimeInfo{
		InstanceID:  r.instanceID,
		Container:   r.containerName,
		Running:     r.running,
		Draining:    r.draining,
		ActiveConns: r.activeConns.Load(),
		LocalPort:   r.hostPort,
	}
}

// spawnReplica 使用应用当前已提交的 spec 创建单个新副本容器（供冷启动唤醒与并发自动扩容复用）。
func (d *Driver) spawnReplica(
	ctx context.Context,
	st *managedApp,
	startNow bool,
) (*managedReplica, error) {
	d.mu.RLock()
	spec := st.spec
	imageRef := st.imageRef
	codeDir := st.codeDir
	depsDir := st.depsDir
	d.mu.RUnlock()
	return d.spawnReplicaForSpec(ctx, st, spec, imageRef, codeDir, depsDir, startNow, true)
}

// spawnReplicaForSpec 使用显式传入的目标版本规格创建并可选启动单个副本容器，
// 允许滚动更新在「新版本完全通过健康探针之前」不覆写旧版本的 st.spec，彻底杜绝发版失败污染旧状态。
func (d *Driver) spawnReplicaForSpec(
	ctx context.Context,
	st *managedApp,
	spec tunnel.ReleaseSpec,
	imageRef, codeDir, depsDir string,
	startNow bool,
	attachNow bool,
) (*managedReplica, error) {
	d.mu.Lock()
	seq := st.nextSeq
	st.nextSeq++
	d.mu.Unlock()

	hostPort, portMap, err := allocateLocalPorts(spec.ContainerPort, spec.PortRoutes)
	if err != nil {
		return nil, err
	}

	instanceID := fmt.Sprintf("r%d", seq)
	containerName := fmt.Sprintf("fndeck-app-%d-v%d-%s", spec.AppID, spec.VersionNo, instanceID)
	_ = d.removeContainer(ctx, containerName)

	if err = d.createContainerWithPorts(ctx, containerName, instanceID, imageRef, spec, codeDir, depsDir, portMap); err != nil {
		return nil, err
	}

	rep := &managedReplica{
		instanceID:    instanceID,
		containerName: containerName,
		releaseID:     spec.ReleaseID,
		hostPort:      hostPort,
		portMap:       portMap,
		running:       false,
		lastActiveAt:  time.Now(),
	}
	if startNow {
		if err = d.startContainer(ctx, containerName); err != nil {
			_ = d.removeContainer(ctx, containerName)
			return nil, err
		}
		readyTimeout := 15 * time.Second
		if spec.Mode == consts.AppModeImage {
			readyTimeout = 30 * time.Second
		}
		if err = d.waitContainerReady(ctx, containerName, hostPort, spec.Mode, readyTimeout); err != nil {
			_ = d.removeContainer(ctx, containerName)
			return nil, err
		}
		rep.running = true
		rep.lastActiveAt = time.Now()
	}

	if attachNow {
		d.mu.Lock()
		st.replicas = append(st.replicas, rep)
		d.mu.Unlock()
	}
	return rep, nil
}

// selectOrScaleReplica 按“显式 InstanceID 定向 → StickyKey 同机一致性哈希 → 最少活跃连接”选择健康副本；
// 无运行副本时经 singleflight 唤醒 0→1；
// 当全部在跑副本均已触及 Concurrency 并发阈值且未超 MaxScale 时，自动单机扩容新副本（N→N+1）；
// 若应用配置了 MinScale == MaxScale（锁定固定副本），runningCount 恒等于 MaxScale，绝不触发扩缩容抖动，彻底消除同机多副本房间脑裂。
func (d *Driver) selectOrScaleReplica(ctx context.Context, appID int64, preferredInstance, stickyKey string) (*managedReplica, error) {
	d.mu.RLock()
	st, ok := d.apps[appID]
	if !ok || st == nil {
		d.mu.RUnlock()
		return nil, gerror.Newf("本地节点未托管应用 ID=%d", appID)
	}
	var (
		best         *managedReplica
		bestConns    int64 = 1<<62 - 1
		runningList  []*managedReplica
		allSaturated = true
		concurrency  = st.spec.Concurrency
		maxScale     = st.spec.MaxScale
	)
	if concurrency <= 0 {
		concurrency = 20
	}
	if maxScale <= 0 {
		maxScale = 1
	}
	for _, r := range st.replicas {
		if r.draining || !r.running {
			continue
		}
		runningList = append(runningList, r)
		c := r.activeConns.Load()
		if preferredInstance != "" && r.instanceID == preferredInstance {
			r.lastActiveAt = time.Now()
			d.mu.RUnlock()
			return r, nil
		}
		if c < int64(concurrency) {
			allSaturated = false
		}
		if c < bestConns {
			best = r
			bestConns = c
		}
	}
	d.mu.RUnlock()

	// 1. 已有健康运行副本：
	// 若携带 StickyKey，则在按序号稳定排序的在跑副本上执行 Jump Consistent Hash，保证同房间/同玩家 100% 落入同一容器。
	if len(runningList) > 0 {
		chosen := best
		if stickyKey != "" && len(runningList) > 1 {
			sort.Slice(runningList, func(i, j int) bool {
				oi, oj := instanceOrderKey(runningList[i].instanceID), instanceOrderKey(runningList[j].instanceID)
				if oi != oj {
					return oi < oj
				}
				return runningList[i].instanceID < runningList[j].instanceID
			})
			idx := tunnel.JumpConsistentHash(tunnel.HashString64(stickyKey), len(runningList))
			chosen = runningList[idx]
		}
		if allSaturated && len(runningList) < maxScale {
			go d.scaleOutOneAsync(appID)
		}
		if chosen != nil {
			d.mu.Lock()
			chosen.lastActiveAt = time.Now()
			d.mu.Unlock()
			return chosen, nil
		}
	}

	// 2. 当前全部副本处于休眠（0 副本运行）：通过 singleflight 合并并发冷启动，保证 0→1 仅唤醒一次
	key := fmt.Sprintf("wake-%d", appID)
	v, err, _ := d.wakeGroup.Do(key, func() (any, error) {
		d.mu.RLock()
		cur := d.apps[appID]
		if cur == nil {
			d.mu.RUnlock()
			return nil, gerror.New("应用已被移除")
		}
		var coldTarget *managedReplica
		for _, r := range cur.replicas {
			if r.draining {
				continue
			}
			if r.running {
				d.mu.RUnlock()
				return r, nil
			}
			if coldTarget == nil {
				coldTarget = r
			}
		}
		d.mu.RUnlock()

		if coldTarget != nil {
			if err := d.startContainer(ctx, coldTarget.containerName); err != nil {
				return nil, err
			}
			readyTimeout := 15 * time.Second
			if cur.spec.Mode == consts.AppModeImage {
				readyTimeout = 30 * time.Second
			}
			if err := d.waitContainerReady(ctx, coldTarget.containerName, coldTarget.hostPort, cur.spec.Mode, readyTimeout); err != nil {
				return nil, err
			}
			d.mu.Lock()
			coldTarget.running = true
			coldTarget.lastActiveAt = time.Now()
			d.mu.Unlock()
			return coldTarget, nil
		}
		return d.spawnReplica(ctx, cur, true)
	})
	if err != nil {
		return nil, err
	}
	return v.(*managedReplica), nil
}

// scaleOutOneAsync 在高并发触发阈值时经 singleflight 防重拉起 1 个额外副本，避免瞬时洪峰同时拉起过多容器。
func (d *Driver) scaleOutOneAsync(appID int64) {
	key := fmt.Sprintf("scaleout-%d", appID)
	_, _, _ = d.scaleGroup.Do(key, func() (any, error) {
		d.mu.RLock()
		st := d.apps[appID]
		if st == nil {
			d.mu.RUnlock()
			return nil, nil
		}
		maxScale := st.spec.MaxScale
		if maxScale <= 0 {
			maxScale = 1
		}
		runningCount := 0
		var cold *managedReplica
		for _, r := range st.replicas {
			if r.draining {
				continue
			}
			if r.running {
				runningCount++
			} else if cold == nil {
				cold = r
			}
		}
		d.mu.RUnlock()

		if runningCount >= maxScale {
			return nil, nil
		}
		sCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if cold != nil {
			readyTimeout := 15 * time.Second
			if st.spec.Mode == consts.AppModeImage {
				readyTimeout = 30 * time.Second
			}
			if err := d.startContainer(sCtx, cold.containerName); err == nil {
				if d.waitContainerReady(sCtx, cold.containerName, cold.hostPort, st.spec.Mode, readyTimeout) == nil {
					d.mu.Lock()
					cold.running = true
					cold.lastActiveAt = time.Now()
					d.mu.Unlock()
				}
			}
			return nil, nil
		}
		_, err := d.spawnReplica(sCtx, st, true)
		return nil, err
	})
}

func normalizeDrainGraceSec(graceSec int) int {
	if graceSec < minDrainGraceSec {
		return defaultDrainGraceSec
	}
	if graceSec > maxDrainGraceSec {
		return maxDrainGraceSec
	}
	return graceSec
}

// drainAndRemoveReplicas 异步优雅排空旧版本副本：
//  1. 立即标记 draining=true 挡住新流量与新长连接；
//  2. 非阻塞向每个在跑副本发送 POST /__drain 通知，便于房间服/长连服务主动迁移房间、落盘并温和断开客户端（未实现 /__drain 的普通应用自动静默忽略）；
//  3. 在可配置的 graceSec 宽限期内等待 activeConns 归零，归零或超时后再发 SIGTERM 停止并删除容器。
func (d *Driver) drainAndRemoveReplicas(appID int64, oldReplicas []*managedReplica, graceSec int) {
	if len(oldReplicas) == 0 {
		return
	}
	graceSec = normalizeDrainGraceSec(graceSec)
	d.mu.Lock()
	for _, r := range oldReplicas {
		if r == nil {
			continue
		}
		r.draining = true
		if r.running && r.hostPort > 0 {
			go d.notifyReplicaDrain(appID, r, graceSec)
		}
	}
	d.mu.Unlock()
	go d.finishDrainReplicas(appID, oldReplicas, graceSec)
}

// drainOneReplica 在逐个滚动更新中下线单个旧副本：
// 先原子标记 draining=true 切走新流量并发 /__drain 通知；
// - 若该旧副本当前无在途连接（activeConns == 0），立即同步停机并移除以释放宿主机内存与端口（确保多实例滚动峰值严格维持 maxSurge=1）；
// - 若仍有活跃长连接，转入后台协程按 graceSec 宽限期优雅排空，不阻塞后续滚动且绝不强制断连。
func (d *Driver) drainOneReplica(appID int64, rep *managedReplica, graceSec int) {
	if rep == nil {
		return
	}
	graceSec = normalizeDrainGraceSec(graceSec)
	d.mu.Lock()
	rep.draining = true
	wasRunning := rep.running
	hostPort := rep.hostPort
	d.mu.Unlock()

	if wasRunning && hostPort > 0 {
		if rep.activeConns.Load() == 0 {
			// 无在途连接：先尽力发一次短超时 /__drain 通知（便于应用刷盘），随后立即同步停止删除释放内存
			d.notifyReplicaDrain(appID, rep, graceSec)
			d.destroyReplicasAndDetach(appID, []*managedReplica{rep})
			return
		}
		go d.notifyReplicaDrain(appID, rep, graceSec)
	}
	if !wasRunning || rep.activeConns.Load() == 0 {
		d.destroyReplicasAndDetach(appID, []*managedReplica{rep})
		return
	}
	go d.finishDrainReplicas(appID, []*managedReplica{rep}, graceSec)
}

func (d *Driver) finishDrainReplicas(appID int64, targets []*managedReplica, graceSec int) {
	deadline := time.Now().Add(time.Duration(graceSec) * time.Second)
	for time.Now().Before(deadline) {
		allZero := true
		for _, r := range targets {
			if r != nil && r.activeConns.Load() > 0 {
				allZero = false
				break
			}
		}
		if allZero {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	d.destroyReplicasAndDetach(appID, targets)
}

func (d *Driver) destroyReplicasAndDetach(appID int64, targets []*managedReplica) {
	if len(targets) == 0 {
		return
	}
	rmCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	removed := make(map[*managedReplica]struct{}, len(targets))
	for _, r := range targets {
		if r == nil {
			continue
		}
		removed[r] = struct{}{}
		if r.running {
			_ = d.stopContainer(rmCtx, r.containerName)
		}
		_ = d.removeContainer(rmCtx, r.containerName)
	}
	d.mu.Lock()
	if st := d.apps[appID]; st != nil {
		kept := make([]*managedReplica, 0, len(st.replicas))
		for _, cur := range st.replicas {
			if _, gone := removed[cur]; !gone {
				kept = append(kept, cur)
			}
		}
		st.replicas = kept
	}
	d.mu.Unlock()
}

// notifyReplicaDrain 尽力向即将下线的容器副本发送 POST /__drain 通知（3 秒超时，失败静默忽略）。
// 业务进程可借此感知排空宽限期，在收到真正 SIGTERM 之前完成游戏房间平滑迁移与状态刷盘。
func (d *Driver) notifyReplicaDrain(appID int64, r *managedReplica, graceSec int) {
	if r == nil || r.hostPort <= 0 {
		return
	}
	body, _ := json.Marshal(map[string]any{
		"app_id":      appID,
		"node_uid":    d.nodeUID,
		"instance_id": r.instanceID,
		"grace_sec":   graceSec,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/__drain", r.hostPort), bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Fndeck-Drain", "1")
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err == nil && resp != nil {
		_ = resp.Body.Close()
	}
}
