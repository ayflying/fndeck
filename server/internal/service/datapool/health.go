package datapool

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/errfmt"
)

const (
	dataNodeHealthInterval      = 60 * time.Second
	dataNodeHealthFailThreshold = 2
	dataNodeHealthCheckMaxAge   = 5 * time.Minute
	dataNodeStaleProvisionAge   = 2 * time.Minute
	dataNodeRecoverWaitTimeout  = 3 * time.Minute
)

var (
	activeProvisionMu    sync.RWMutex
	activeProvisionNodes = make(map[int64]int)

	healthFailMu     sync.Mutex
	healthFailCounts = make(map[int64]int)

	healthMonitorOnce sync.Once
)

// acquireActiveProvision 登记当前 Hub 进程内正在执行异步部署/恢复的数据节点，
// 防止后台健康巡检或详情页实时探测与在途创建/扩容任务产生竞态。
func acquireActiveProvision(nodeID int64) func() {
	if nodeID <= 0 {
		return func() {}
	}
	activeProvisionMu.Lock()
	activeProvisionNodes[nodeID]++
	activeProvisionMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			activeProvisionMu.Lock()
			if activeProvisionNodes[nodeID] <= 1 {
				delete(activeProvisionNodes, nodeID)
			} else {
				activeProvisionNodes[nodeID]--
			}
			activeProvisionMu.Unlock()
		})
	}
}

func isActiveProvisionRunning(nodeID int64) bool {
	if nodeID <= 0 {
		return false
	}
	activeProvisionMu.RLock()
	running := activeProvisionNodes[nodeID] > 0
	activeProvisionMu.RUnlock()
	return running
}

func resetHealthFailCount(nodeID int64) {
	healthFailMu.Lock()
	delete(healthFailCounts, nodeID)
	healthFailMu.Unlock()
}

func incHealthFailCount(nodeID int64) int {
	healthFailMu.Lock()
	healthFailCounts[nodeID]++
	cnt := healthFailCounts[nodeID]
	healthFailMu.Unlock()
	return cnt
}

// isInitWaitingError 识别旧版部署流程在容器启动后写下的等待初始化提示，供 Hub 重启后自动识别并续探。
func isInitWaitingError(lastErr string) bool {
	trimmed := strings.TrimSpace(lastErr)
	if trimmed == "" {
		return false
	}
	return strings.Contains(trimmed, "正在等待初始化就绪") ||
		strings.Contains(trimmed, "正在后台初始化") ||
		strings.Contains(trimmed, "正在等待数据库初始化")
}

// isDetailMembersHealthy 判断 DetailNode 实时探测出的成员列表是否表明该数据节点已具备对外服务能力。
func isDetailMembersHealthy(target *entity.DataNodes, members []v1.DataNodeMemberDetail) bool {
	if target == nil || len(members) == 0 {
		return false
	}
	if target.EngineType == consts.DataEnginePG {
		writerOnline := false
		readerOnline := false
		needReader := strings.TrimSpace(target.ReadDsnCipher) != ""
		for _, m := range members {
			if m.Status != consts.NodeStatusOnline {
				continue
			}
			switch m.Role {
			case "writer":
				writerOnline = true
			case "reader":
				readerOnline = true
			}
		}
		if !writerOnline {
			return false
		}
		return !needReader || readerOnline
	}

	switch target.Mode {
	case consts.DataModeCluster:
		for _, m := range members {
			if m.Status == consts.NodeStatusOnline && m.Role == "master" && strings.TrimSpace(m.Slots) != "" {
				return true
			}
		}
		return false
	case consts.DataModeSentinel:
		sentinelOnline := false
		masterOnline := false
		for _, m := range members {
			if m.Status != consts.NodeStatusOnline {
				continue
			}
			switch m.Role {
			case "sentinel":
				sentinelOnline = true
			case "master":
				masterOnline = true
			}
		}
		return sentinelOnline && masterOnline
	default:
		for _, m := range members {
			if m.Status == consts.NodeStatusOnline {
				return true
			}
		}
		return false
	}
}

func isMemberAddrOnline(members []v1.DataNodeMemberDetail, targetAddr string) bool {
	want := strings.ToLower(strings.TrimSpace(targetAddr))
	if want == "" {
		return false
	}
	for _, m := range members {
		if m.Status == consts.NodeStatusOnline && strings.EqualFold(strings.TrimSpace(m.Addr), want) {
			return true
		}
	}
	return false
}

// finalizeStuckProvisionTask 将残留为 running 的异步创建任务收敛为 succeeded，避免控制台永久显示创建中。
func finalizeStuckProvisionTask(extra *nodeExtra, stage, logLine string) bool {
	if extra == nil || extra.ProvisionTask == nil || extra.ProvisionTask.Status != "running" {
		return false
	}
	extra.ProvisionTask.Status = "succeeded"
	extra.ProvisionTask.Progress = 100
	extra.ProvisionTask.Error = ""
	if strings.TrimSpace(stage) != "" {
		extra.ProvisionTask.Stage = strings.TrimSpace(stage)
	}
	if strings.TrimSpace(extra.ProvisionTask.FinishedAt) == "" {
		extra.ProvisionTask.FinishedAt = time.Now().Format(time.RFC3339)
	}
	if strings.TrimSpace(logLine) != "" {
		appendProvisionLogLine(extra.ProvisionTask, logLine)
	}
	return true
}

// reconcileNodeHealthFromDetail 在 DetailNode 实时探测完成后，若确认集群已健康在线且非人工排空/在途创建，
// 自动将数据库中陈旧的 offline/provisioning 状态与残留 last_error 同步修正为 online，消除父子行状态矛盾。
func reconcileNodeHealthFromDetail(ctx context.Context, target *entity.DataNodes, extra *nodeExtra, members []v1.DataNodeMemberDetail) bool {
	if target == nil || extra == nil {
		return false
	}
	if target.Status == consts.NodeStatusDraining || isActiveProvisionRunning(target.Id) {
		return false
	}
	if !isDetailMembersHealthy(target, members) {
		return false
	}

	resetHealthFailCount(target.Id)
	markDataNodeClusterHealthy(ctx, target.Id)

	needStatusHeal := target.Status == consts.NodeStatusOffline || target.Status == consts.NodeStatusProvisioning
	needClearErr := strings.TrimSpace(target.LastError) != ""
	needTaskHeal := false
	if extra.ProvisionTask != nil && extra.ProvisionTask.Status == "running" {
		if extra.ProvisionTask.Action != "provision_member" || isMemberAddrOnline(members, extra.ProvisionTask.Target) {
			needTaskHeal = true
		}
	}
	if !needStatusHeal && !needClearErr && !needTaskHeal {
		return false
	}

	provisionExtraMu.Lock()
	defer provisionExtraMu.Unlock()

	now := gtime.Now()
	patch := do.DataNodes{
		Status:      consts.NodeStatusOnline,
		LastError:   "",
		LastCheckAt: now,
	}
	if needTaskHeal {
		finalizeStuckProvisionTask(extra, "实时探测已确认节点在线", "详情实时探测确认主实例已就绪，自动同步节点为在线状态")
		if rawExtra, err := json.Marshal(extra); err == nil {
			patch.ExtraJson = string(rawExtra)
			target.ExtraJson = string(rawExtra)
		}
	}
	if _, err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: target.Id}).Data(patch).Update(); err != nil {
		g.Log().Warningf(ctx, "DetailNode 自愈写回数据节点 %s(%d) 状态失败: %v", target.Name, target.Id, err)
		return false
	}

	target.Status = consts.NodeStatusOnline
	target.LastError = ""
	target.LastCheckAt = now
	InvalidateCache(target.Id)
	clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(target.Id, 10))
	g.Log().Infof(ctx, "数据节点 %s(%d) 经实时探测确认健康，已自动自愈为 online", target.Name, target.Id)
	return true
}

// StartHealthMonitor 启动数据节点开机自愈与低频后台健康巡检（每 60 秒一次），
// 确保 Hub 重启不会永久卡死异步部署任务，也能自动感知数据库断线与恢复上线。
func StartHealthMonitor(ctx context.Context) {
	healthMonitorOnce.Do(func() {
		go runHealthMonitorLoop(ctx)
	})
}

func runHealthMonitorLoop(ctx context.Context) {
	// 启动后稍等 3 秒，待数据库连接与集群总线初始化稳定再执行首轮恢复巡检
	select {
	case <-ctx.Done():
		return
	case <-time.After(3 * time.Second):
	}

	recoverInterruptedDataNodes(ctx)

	ticker := time.NewTicker(dataNodeHealthInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runDataNodesHealthSweep(ctx)
		}
	}
}

// recoverInterruptedDataNodes 扫描 Hub 启动前因进程退出而中断的创建/初始化任务，
// 立刻探测已就绪节点使其恢复在线，对尚未就绪的托管节点在后台继续等待直至就绪或超时。
func recoverInterruptedDataNodes(ctx context.Context) {
	var nodes []*entity.DataNodes
	if err := dao.DataNodes.Ctx(ctx).OrderAsc(dao.DataNodes.Columns().Id).Scan(&nodes); err != nil {
		g.Log().Warningf(ctx, "启动扫描待恢复数据节点失败: %v", err)
		return
	}
	for _, n := range nodes {
		if n == nil || isActiveProvisionRunning(n.Id) {
			continue
		}
		extra := parseNodeExtra(n.ExtraJson)
		hasRunningTask := extra.ProvisionTask != nil && extra.ProvisionTask.Status == "running"
		isStuckInit := n.Status == consts.NodeStatusProvisioning ||
			hasRunningTask ||
			(n.Status == consts.NodeStatusOffline && isInitWaitingError(n.LastError))
		if !isStuckInit {
			continue
		}
		go recoverSingleInterruptedNode(ctx, n.Id)
	}
}

func recoverSingleInterruptedNode(ctx context.Context, nodeID int64) {
	var n *entity.DataNodes
	if err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: nodeID}).Scan(&n); err != nil || n == nil {
		return
	}
	if isActiveProvisionRunning(n.Id) {
		return
	}

	extra := parseNodeExtra(n.ExtraJson)
	isMemberTask := extra.ProvisionTask != nil &&
		extra.ProvisionTask.Status == "running" &&
		extra.ProvisionTask.Action == "provision_member"

	// 1. 若不是成员扩容任务，先立即探测一次：若数据库早已就绪，直接幂等转在线并收尾
	if !isMemberTask {
		if ok, _ := probeAndSyncSingleDataNode(ctx, n, true); ok {
			return
		}
	}

	// 2. 多副本 Hub 防抢占保护：若 LastCheckAt 在近 25 秒内刚刷新过，先观察 20 秒确认没有其他副本正在推进该任务
	if n.LastCheckAt != nil && !n.LastCheckAt.IsZero() && time.Since(n.LastCheckAt.Time) < 25*time.Second {
		prevCheck := n.LastCheckAt.Time
		select {
		case <-ctx.Done():
			return
		case <-time.After(20 * time.Second):
		}
		var recheck *entity.DataNodes
		if err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: nodeID}).Scan(&recheck); err != nil || recheck == nil {
			return
		}
		if recheck.LastCheckAt != nil && recheck.LastCheckAt.Time.After(prevCheck) {
			return
		}
		n = recheck
		extra = parseNodeExtra(n.ExtraJson)
	}

	if isActiveProvisionRunning(n.Id) {
		return
	}
	release := acquireActiveProvision(n.Id)
	defer release()

	// 3. 成员扩容任务被 Hub 重启打断：主库仍可能在线，先检查目标是否已并入，否则明确标记失败提示管理员重试
	if extra.ProvisionTask != nil && extra.ProvisionTask.Status == "running" && extra.ProvisionTask.Action == "provision_member" {
		plainDSN, _ := crypto.DecryptSecret(n.DsnCipher)
		readDSN := ""
		if strings.TrimSpace(n.ReadDsnCipher) != "" {
			readDSN, _ = crypto.DecryptSecret(n.ReadDsnCipher)
		}
		target := strings.TrimSpace(extra.ProvisionTask.Target)
		alreadyJoined := target != "" && (strings.Contains(strings.ToLower(plainDSN), strings.ToLower(target)) ||
			strings.Contains(strings.ToLower(readDSN), strings.ToLower(target)))
		if alreadyJoined {
			updateProvisionProgress(
				ctx, n.Id, 100,
				"扩容成员已并入集群",
				fmt.Sprintf("Hub 重启后核验成员 %s 已在集群连接串中，自动收尾扩容任务", target),
				"succeeded", "", "", nil,
			)
		} else {
			errMsg := "Hub 重启导致后台成员扩容任务中断，可检查成员状态或重新发起扩容"
			updateProvisionProgress(
				ctx, n.Id, 0,
				"成员扩容任务因服务重启中断",
				errMsg,
				"failed", errMsg, "", nil,
			)
		}
		return
	}

	// 4. 新建节点 / 旧版等待初始化节点：在后台续等最多 3 分钟（每 5 秒探测一次）
	g.Log().Infof(ctx, "Hub 启动恢复接管未就绪数据节点 %s(%d)，开始续等探测（上限 %s）", n.Name, n.Id, dataNodeRecoverWaitTimeout)
	deadline := time.Now().Add(dataNodeRecoverWaitTimeout)
	var lastProbeErr error
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return
		}
		var fresh *entity.DataNodes
		if err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: nodeID}).Scan(&fresh); err != nil || fresh == nil {
			return
		}
		if fresh.Status == consts.NodeStatusOnline && strings.TrimSpace(fresh.LastError) == "" {
			return
		}
		ok, pErr := probeAndSyncSingleDataNode(ctx, fresh, true)
		if ok {
			g.Log().Infof(ctx, "数据节点 %s(%d) 经启动自愈续探已就绪并恢复在线", fresh.Name, fresh.Id)
			return
		}
		lastProbeErr = pErr
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}

	// 超时仍未就绪：收敛为 offline 并收尾残留的 ProvisionTask，防止前端永远转圈
	errText := "等待数据库初始化就绪超时，请检查目标算力节点容器日志或点击手动探测"
	if lastProbeErr != nil {
		errText = truncateStr(errfmt.Friendly(lastProbeErr), 220)
	}
	updateProvisionProgress(
		ctx, n.Id, 0,
		"启动恢复探测超时",
		fmt.Sprintf("Hub 重启后持续探测超时：%s", errText),
		"failed", errText,
		consts.NodeStatusOffline, &errText,
	)
}

// runDataNodesHealthSweep 执行一轮全量数据节点轻量健康巡检（有界并发，低写入开销）。
func runDataNodesHealthSweep(ctx context.Context) {
	var nodes []*entity.DataNodes
	if err := dao.DataNodes.Ctx(ctx).OrderAsc(dao.DataNodes.Columns().Id).Scan(&nodes); err != nil {
		g.Log().Warningf(ctx, "数据节点定时健康巡检查询列表失败: %v", err)
		return
	}
	if len(nodes) == 0 {
		return
	}

	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, n := range nodes {
		if n == nil || isActiveProvisionRunning(n.Id) {
			continue
		}
		// 若节点处于 provisioning 且近 2 分钟内仍有心跳更新，可能正由其他 Hub 副本部署中，本轮跳过
		if n.Status == consts.NodeStatusProvisioning &&
			n.LastCheckAt != nil && !n.LastCheckAt.IsZero() &&
			time.Since(n.LastCheckAt.Time) < dataNodeStaleProvisionAge {
			continue
		}
		wg.Add(1)
		go func(node *entity.DataNodes) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			_, _ = probeAndSyncSingleDataNode(ctx, node, false)
		}(n)
	}
	wg.Wait()
}

// probeAndSyncSingleDataNode 探测单个数据节点连通性，并按结果同步更新状态、版本与残留任务。
// recoveryMode=true 时（开机恢复阶段）仅在探测成功时直接写回 online，不在单次失败时立即判离线。
func probeAndSyncSingleDataNode(ctx context.Context, n *entity.DataNodes, recoveryMode bool) (bool, error) {
	if n == nil {
		return false, nil
	}
	plainDSN, err := crypto.DecryptSecret(n.DsnCipher)
	if err != nil || strings.TrimSpace(plainDSN) == "" {
		return false, err
	}
	readDSN := ""
	if strings.TrimSpace(n.ReadDsnCipher) != "" {
		readDSN, _ = crypto.DecryptSecret(n.ReadDsnCipher)
	}
	extra := parseNodeExtra(n.ExtraJson)

	_, _, detectedVer, memberVers, probeErr := ProbeConnectionWithVersion(ctx, n.EngineType, n.Mode, plainDSN, readDSN, extra.MasterName)
	if probeErr == nil {
		resetHealthFailCount(n.Id)
		markDataNodeClusterHealthy(ctx, n.Id)

		provisionExtraMu.Lock()
		defer provisionExtraMu.Unlock()

		var fresh *entity.DataNodes
		if err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: n.Id}).Scan(&fresh); err != nil || fresh == nil {
			return true, nil
		}
		freshExtra := parseNodeExtra(fresh.ExtraJson)
		extraChanged := mergeDetectedVersions(&freshExtra, detectedVer, memberVers)
		if freshExtra.ProvisionTask != nil &&
			freshExtra.ProvisionTask.Status == "running" &&
			freshExtra.ProvisionTask.Action != "provision_member" {
			if finalizeStuckProvisionTask(&freshExtra, "巡检确认节点已就绪上线", "后台健康巡检探测通过，自动将节点恢复为在线状态") {
				extraChanged = true
			}
		}

		nextStatus := consts.NodeStatusOnline
		if fresh.Status == consts.NodeStatusDraining {
			nextStatus = consts.NodeStatusDraining
		}
		statusChanged := fresh.Status != nextStatus
		errChanged := strings.TrimSpace(fresh.LastError) != ""
		staleCheck := fresh.LastCheckAt == nil || fresh.LastCheckAt.IsZero() || time.Since(fresh.LastCheckAt.Time) >= dataNodeHealthCheckMaxAge

		if !statusChanged && !errChanged && !extraChanged && !staleCheck {
			return true, nil
		}

		patch := do.DataNodes{
			Status:      nextStatus,
			LastError:   "",
			LastCheckAt: gtime.Now(),
		}
		if extraChanged {
			if rawExtra, mErr := json.Marshal(freshExtra); mErr == nil {
				patch.ExtraJson = string(rawExtra)
			}
		}
		if _, uErr := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: fresh.Id}).Data(patch).Update(); uErr != nil {
			g.Log().Warningf(ctx, "更新数据节点 %s(%d) 健康状态失败: %v", fresh.Name, fresh.Id, uErr)
			return true, nil
		}
		if statusChanged {
			InvalidateCache(fresh.Id)
			clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(fresh.Id, 10))
			g.Log().Infof(ctx, "数据节点 %s(%d) 健康巡检通过，状态已从 %s 自动恢复为 %s", fresh.Name, fresh.Id, fresh.Status, nextStatus)
		}
		return true, nil
	}

	if recoveryMode {
		return false, probeErr
	}

	// 多 Hub 防脑裂保护：若集群内其他 Hub 副本在最近 95 秒内刚确认该数据节点在线健康，
	// 说明仅本副本到该内网段存在网络隔离，不得误覆盖数据库状态为 offline 引发反复抖动。
	if isDataNodeClusterHealthy(ctx, n.Id) {
		g.Log().Debugf(ctx, "数据节点 %s(%d) 本副本探测失败，但集群内其他 Hub 刚确认在线，跳过写离线", n.Name, n.Id)
		return false, probeErr
	}

	failCnt := incHealthFailCount(n.Id)
	friendlyErr := truncateStr(errfmt.Friendly(probeErr), 240)

	// 在线节点要求连续失败达到阈值再置离线，过滤偶发网络抖动；
	// 已经离线或卡在超期 provisioning 的节点则直接刷新真实失败原因。
	if n.Status == consts.NodeStatusOnline && failCnt < dataNodeHealthFailThreshold {
		g.Log().Debugf(ctx, "数据节点 %s(%d) 健康巡检第 %d 次失败（暂不切离线）: %s", n.Name, n.Id, failCnt, friendlyErr)
		return false, probeErr
	}

	// 对 Agent 托管的数据节点执行自动自愈（优先纠偏漂移/错误 IP，单实例容器停止时自动拉起，带 3 分钟分布式冷却锁）
	if len(extra.ManagedMembers) > 0 && n.Status != consts.NodeStatusDraining {
		if healed, healErr := trySelfHealManagedDataNode(ctx, n, plainDSN, readDSN, extra); healed {
			return true, nil
		} else if strings.TrimSpace(healErr) != "" {
			friendlyErr = healErr
		}
	}

	provisionExtraMu.Lock()
	defer provisionExtraMu.Unlock()

	var fresh *entity.DataNodes
	if err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: n.Id}).Scan(&fresh); err != nil || fresh == nil {
		return false, probeErr
	}
	if fresh.Status == consts.NodeStatusDraining || isActiveProvisionRunning(fresh.Id) {
		return false, probeErr
	}

	nextStatus := consts.NodeStatusOffline
	statusChanged := fresh.Status != nextStatus
	errChanged := strings.TrimSpace(fresh.LastError) != friendlyErr
	freshExtra := parseNodeExtra(fresh.ExtraJson)
	extraChanged := false
	if fresh.Status == consts.NodeStatusProvisioning &&
		freshExtra.ProvisionTask != nil &&
		freshExtra.ProvisionTask.Status == "running" {
		freshExtra.ProvisionTask.Status = "failed"
		freshExtra.ProvisionTask.Stage = "后台部署超时或中断"
		freshExtra.ProvisionTask.Error = friendlyErr
		freshExtra.ProvisionTask.FinishedAt = time.Now().Format(time.RFC3339)
		appendProvisionLogLine(freshExtra.ProvisionTask, fmt.Sprintf("巡检确认节点仍不可达：%s", friendlyErr))
		extraChanged = true
	}

	staleCheck := fresh.LastCheckAt == nil || fresh.LastCheckAt.IsZero() || time.Since(fresh.LastCheckAt.Time) >= dataNodeHealthCheckMaxAge
	if !statusChanged && !errChanged && !extraChanged && !staleCheck {
		return false, probeErr
	}

	patch := do.DataNodes{
		Status:      nextStatus,
		LastError:   friendlyErr,
		LastCheckAt: gtime.Now(),
	}
	if extraChanged {
		if rawExtra, mErr := json.Marshal(freshExtra); mErr == nil {
			patch.ExtraJson = string(rawExtra)
		}
	}
	if _, uErr := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: fresh.Id}).Data(patch).Update(); uErr == nil && statusChanged {
		InvalidateCache(fresh.Id)
		clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(fresh.Id, 10))
		g.Log().Warningf(ctx, "数据节点 %s(%d) 连续 %d 次健康巡检失败，已标记为 offline: %s", fresh.Name, fresh.Id, failCnt, friendlyErr)
	}
	return false, probeErr
}

// mergeDetectedVersions 将实时探测到的引擎版本与成员版本合并进 nodeExtra，仅在确实发生变化时返回 true。
func mergeDetectedVersions(extra *nodeExtra, detectedVer string, memberVers map[string]string) bool {
	if extra == nil {
		return false
	}
	changed := false
	if v := strings.TrimSpace(detectedVer); v != "" && extra.EngineVersion != v {
		extra.EngineVersion = v
		changed = true
	}
	if len(memberVers) > 0 {
		if extra.MemberVersions == nil {
			extra.MemberVersions = make(map[string]string, len(memberVers))
		}
		for k, v := range memberVers {
			val := strings.TrimSpace(v)
			if val == "" {
				continue
			}
			key := strings.ToLower(strings.TrimSpace(k))
			if extra.MemberVersions[key] != val {
				extra.MemberVersions[key] = val
				changed = true
			}
		}
	}
	return changed
}
