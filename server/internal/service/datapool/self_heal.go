package datapool

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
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
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	clusterHealthyLeaseTTL = 95 * time.Second
	managedSelfHealTTL     = 3 * time.Minute
)

var (
	localHealCooldownMu sync.Mutex
	localHealCooldownAt = make(map[int64]time.Time)
)

func clusterHealthyKey(nodeID int64) string {
	return fmt.Sprintf("fnd:dp:healthy:%d", nodeID)
}

func managedSelfHealLockKey(nodeID int64) string {
	return fmt.Sprintf("fnd:dp:heal:%d", nodeID)
}

// markDataNodeClusterHealthy 在共享 Redis 记录该数据节点刚被某台 Hub 探测为健康，
// 防止跨机房多 Hub 副本中某台无法直连内网段的副 Hub 误将其覆盖回 offline 引发反复闪断。
func markDataNodeClusterHealthy(ctx context.Context, nodeID int64) {
	rc := redisclient.Default()
	if rc == nil || nodeID <= 0 {
		return
	}
	rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	owner := tunnel.DefaultHub().PeerURL()
	if owner == "" {
		owner = "hub"
	}
	_ = rc.Set(rCtx, clusterHealthyKey(nodeID), owner, clusterHealthyLeaseTTL).Err()
}

// isDataNodeClusterHealthy 判断最近 95 秒内是否已有其他 Hub 副本确认该数据节点在线健康。
func isDataNodeClusterHealthy(ctx context.Context, nodeID int64) bool {
	rc := redisclient.Default()
	if rc == nil || nodeID <= 0 {
		return false
	}
	rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	n, err := rc.Exists(rCtx, clusterHealthyKey(nodeID)).Result()
	return err == nil && n > 0
}

// tryAcquireSelfHealCooldown 为指定数据节点申请自愈冷却锁（3 分钟内至多执行一次），防止多 Hub 并发自愈或失败风暴。
func tryAcquireSelfHealCooldown(ctx context.Context, nodeID int64) bool {
	if nodeID <= 0 {
		return false
	}
	if rc := redisclient.Default(); rc != nil {
		rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		ok, err := rc.SetNX(rCtx, managedSelfHealLockKey(nodeID), "1", managedSelfHealTTL).Result()
		if err == nil {
			return ok
		}
	}
	localHealCooldownMu.Lock()
	defer localHealCooldownMu.Unlock()
	now := time.Now()
	if last, ok := localHealCooldownAt[nodeID]; ok && now.Sub(last) < managedSelfHealTTL {
		return false
	}
	localHealCooldownAt[nodeID] = now
	return true
}

// trySelfHealManagedDataNode 对算力节点托管（Agent 创建）但探测失败的数据节点执行两阶段安全自愈：
// 1. 若承载 Agent 在线且宿主机上报 IP 池中存在更优可达 IP（如旧 IP 漂移或曾误填域名），优先无停机探测并自动纠偏 DSN；
// 2. 若为单实例托管节点且容器异常退出/缺失，纠正错误 Host 后下发 CmdDataContainerUp 保留数据卷原地拉起（非托管容器由 Agent 标签守卫拒绝覆盖）。
// 返回值 healed=true 表示已成功自愈上线；healErr 非空表示自愈过程观测到更精准的根因（如宿主机端口/同名容器冲突）。
func trySelfHealManagedDataNode(
	ctx context.Context,
	n *entity.DataNodes,
	plainDSN, readDSN string,
	extra nodeExtra,
) (healed bool, healErr string) {
	if n == nil || len(extra.ManagedMembers) == 0 {
		return false, ""
	}
	if n.Status == consts.NodeStatusDraining || isActiveProvisionRunning(n.Id) {
		return false, ""
	}
	if !tryAcquireSelfHealCooldown(ctx, n.Id) {
		return false, ""
	}

	release := acquireActiveProvision(n.Id)
	defer release()

	// 阶段 1：尝试通过承载算力节点上报的多 IP 池纠偏陈旧/不可达 IP（零重启、零风险）
	if ok := tryHealManagedMemberIPs(ctx, n, plainDSN, readDSN, extra); ok {
		return true, ""
	}

	// 阶段 2：仅对单实例算力托管节点尝试自动拉起异常停止/缺失的托管容器，多节点集群避免误动拓扑
	if len(extra.ManagedMembers) != 1 {
		return false, ""
	}
	m := extra.ManagedMembers[0]
	if strings.TrimSpace(m.AgentNodeUid) == "" || !tunnel.DefaultHub().IsOnline(m.AgentNodeUid) {
		return false, ""
	}

	// 若原记录的 Host 已不在该 Agent 当前有效 IP 池中（如历史误填域名或失效 VPN IP），自动切换为该 Agent 最优可达 IP
	nextHost := m.Host
	if optimal := pickAgentBestHostByUID(m.AgentNodeUid); optimal != "" && !hostInAgentPool(m.AgentNodeUid, m.Host) {
		nextHost = optimal
	}

	updatedMeta := m
	updatedWriteDSN := plainDSN
	updatedReadDSN := readDSN
	if !strings.EqualFold(strings.TrimSpace(nextHost), strings.TrimSpace(m.Host)) {
		updatedMeta.Host = nextHost
		updatedMeta.Addr = net.JoinHostPort(nextHost, strconv.Itoa(m.Port))
		if updatedMeta.SentinelPort > 0 {
			updatedMeta.SentinelAddr = net.JoinHostPort(nextHost, strconv.Itoa(updatedMeta.SentinelPort))
		}
		updatedWriteDSN = replaceHostPortInDSN(plainDSN, m.Host, m.Port, nextHost, m.Port)
		if updatedMeta.SentinelPort > 0 {
			updatedWriteDSN = replaceHostPortInDSN(updatedWriteDSN, m.Host, m.SentinelPort, nextHost, m.SentinelPort)
		}
		if updatedReadDSN != "" {
			updatedReadDSN = replaceHostPortInDSN(updatedReadDSN, m.Host, m.Port, nextHost, m.Port)
		}
	}

	spec, sentSpec, specErr := buildSelfHealSpecs(n.EngineType, n.Mode, updatedMeta, updatedWriteDSN, extra.MasterName)
	if specErr != nil {
		return false, ""
	}

	g.Log().Infof(ctx, "触发托管数据节点 %s(%d) 自动自愈：通知在线算力节点 %s 恢复容器 %s（接入地址 %s）",
		n.Name, n.Id, updatedMeta.AgentNodeUid, updatedMeta.ContainerName, updatedMeta.Addr)

	if err := callAgentDataContainerUp(ctx, updatedMeta.AgentNodeUid, spec); err != nil {
		msg := truncateStr(errfmt.Friendly(err), 240)
		g.Log().Warningf(ctx, "托管数据节点 %s(%d) 自动拉起容器失败: %s", n.Name, n.Id, msg)
		return false, msg
	}
	if sentSpec != nil {
		if err := callAgentDataContainerUp(ctx, updatedMeta.AgentNodeUid, *sentSpec); err != nil {
			msg := truncateStr(errfmt.Friendly(err), 240)
			g.Log().Warningf(ctx, "托管数据节点 %s(%d) 自动拉起哨兵容器失败: %s", n.Name, n.Id, msg)
			return false, msg
		}
	}

	// 容器拉起后最多等待 15 秒探测就绪，探测通过后写回最新 Host/DSN 与 online 状态
	deadline := time.Now().Add(15 * time.Second)
	for {
		_, _, detectedVer, memberVers, pErr := ProbeConnectionWithVersion(ctx, n.EngineType, n.Mode, updatedWriteDSN, updatedReadDSN, extra.MasterName)
		if pErr == nil {
			extra.ManagedMembers[0] = updatedMeta
			mergeDetectedVersions(&extra, detectedVer, memberVers)
			persistSelfHealedDataNode(ctx, n.Id, n.EngineType, updatedWriteDSN, updatedReadDSN, extra,
				fmt.Sprintf("自动自愈拉起容器 %s 成功并恢复在线（地址 %s）", updatedMeta.ContainerName, updatedMeta.Addr))
			markDataNodeClusterHealthy(ctx, n.Id)
			resetHealthFailCount(n.Id)
			return true, ""
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return false, truncateStr(errfmt.Friendly(pErr), 240)
		}
		select {
		case <-ctx.Done():
			return false, ""
		case <-time.After(3 * time.Second):
		}
	}
}

// tryHealManagedMemberIPs 检查托管数据节点的承载 Agent 是否上报了新的可达 IP，若替换后可直接连通则无停机纠偏落盘。
func tryHealManagedMemberIPs(
	ctx context.Context,
	n *entity.DataNodes,
	plainDSN, readDSN string,
	extra nodeExtra,
) bool {
	nextWriteDSN := plainDSN
	nextReadDSN := readDSN
	nextMembers := append([]v1.ManagedMemberMeta(nil), extra.ManagedMembers...)
	changed := false
	changeDesc := make([]string, 0, len(nextMembers))

	for i := range nextMembers {
		m := &nextMembers[i]
		if strings.TrimSpace(m.AgentNodeUid) == "" || m.Port <= 0 {
			continue
		}
		candidates := collectHealHostCandidates(m.AgentNodeUid, m.Host)
		if len(candidates) == 0 {
			continue
		}
		for _, candIP := range candidates {
			testWrite := replaceHostPortInDSN(nextWriteDSN, m.Host, m.Port, candIP, m.Port)
			if m.SentinelPort > 0 {
				testWrite = replaceHostPortInDSN(testWrite, m.Host, m.SentinelPort, candIP, m.SentinelPort)
			}
			testRead := nextReadDSN
			if testRead != "" {
				testRead = replaceHostPortInDSN(testRead, m.Host, m.Port, candIP, m.Port)
			}
			if testWrite == nextWriteDSN && testRead == nextReadDSN {
				continue
			}
			pCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			_, _, detectedVer, memberVers, err := ProbeConnectionWithVersion(pCtx, n.EngineType, n.Mode, testWrite, testRead, extra.MasterName)
			cancel()
			if err != nil {
				continue
			}

			oldHost := m.Host
			m.Host = candIP
			m.Addr = net.JoinHostPort(candIP, strconv.Itoa(m.Port))
			if m.SentinelPort > 0 {
				m.SentinelAddr = net.JoinHostPort(candIP, strconv.Itoa(m.SentinelPort))
			}
			nextWriteDSN = testWrite
			nextReadDSN = testRead
			mergeDetectedVersions(&extra, detectedVer, memberVers)
			changed = true
			changeDesc = append(changeDesc, fmt.Sprintf("%s -> %s", oldHost, candIP))
			break
		}
	}
	if !changed {
		return false
	}

	extra.ManagedMembers = nextMembers
	persistSelfHealedDataNode(ctx, n.Id, n.EngineType, nextWriteDSN, nextReadDSN, extra,
		fmt.Sprintf("通过算力节点上报 IP 池自动纠偏接入地址（%s）并恢复在线", strings.Join(changeDesc, ", ")))
	markDataNodeClusterHealthy(ctx, n.Id)
	resetHealthFailCount(n.Id)
	return true
}

func persistSelfHealedDataNode(
	ctx context.Context,
	nodeID int64,
	engineType, writeDSN, readDSN string,
	extra nodeExtra,
	logMsg string,
) {
	provisionExtraMu.Lock()
	defer provisionExtraMu.Unlock()

	if extra.ProvisionTask != nil && extra.ProvisionTask.Status != "succeeded" {
		extra.ProvisionTask.Status = "succeeded"
		extra.ProvisionTask.Progress = 100
		extra.ProvisionTask.Stage = "已自动自愈上线"
		extra.ProvisionTask.Error = ""
		extra.ProvisionTask.FinishedAt = time.Now().Format(time.RFC3339)
		appendProvisionLogLine(extra.ProvisionTask, logMsg)
	}

	patch := do.DataNodes{
		Status:      consts.NodeStatusOnline,
		LastError:   "",
		LastCheckAt: gtime.Now(),
	}
	if cipher, err := crypto.EncryptSecret(writeDSN); err == nil && cipher != "" {
		patch.DsnCipher = cipher
		patch.EndpointPreview = MaskEndpointPreview(engineType, writeDSN)
	}
	if strings.TrimSpace(readDSN) != "" {
		if rCipher, err := crypto.EncryptSecret(readDSN); err == nil && rCipher != "" {
			patch.ReadDsnCipher = rCipher
		}
	}
	if rawExtra, err := json.Marshal(extra); err == nil {
		patch.ExtraJson = string(rawExtra)
	}
	if _, err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: nodeID}).Data(patch).Update(); err != nil {
		g.Log().Warningf(ctx, "写回托管数据节点(%d)自愈结果失败: %v", nodeID, err)
		return
	}
	InvalidateCache(nodeID)
	clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(nodeID, 10))
	g.Log().Infof(ctx, "托管数据节点(%d) %s", nodeID, logMsg)
}

func buildSelfHealSpecs(
	engineType, mode string,
	meta v1.ManagedMemberMeta,
	plainDSN, masterName string,
) (primary tunnel.DataContainerSpec, sentinel *tunnel.DataContainerSpec, err error) {
	switch engineType {
	case consts.DataEnginePG:
		pg, pErr := parsePGConnectionDSN(plainDSN)
		if pErr != nil {
			return tunnel.DataContainerSpec{}, nil, pErr
		}
		spec := buildManagedPGPrimarySpec(meta, pg.Password)
		spec.CreateOnly = false
		return spec, nil, nil
	case consts.DataEngineRedis:
		opts, rErr := redisclient.ParseUniversalOptions(plainDSN, masterName)
		if rErr != nil {
			return tunnel.DataContainerSpec{}, nil, rErr
		}
		spec := buildManagedRedisSpec(mode, meta, opts.Password, "", 0)
		spec.CreateOnly = false
		if mode == consts.DataModeSentinel && meta.SentinelPort > 0 {
			mName := strings.TrimSpace(masterName)
			if mName == "" {
				mName = "mymaster"
			}
			s := buildManagedRedisSentinelSpec(meta, opts.Password, mName, meta.Host, meta.Port)
			s.CreateOnly = false
			return spec, &s, nil
		}
		return spec, nil, nil
	default:
		return tunnel.DataContainerSpec{}, nil, fmt.Errorf("不支持的引擎类型: %s", engineType)
	}
}

func pickAgentBestHostByUID(agentNodeUID string) string {
	hub := tunnel.DefaultHub()
	return pickOptimalAgentHost(
		strings.TrimSpace(hub.ClientIP(agentNodeUID)),
		hub.HostIPs(agentNodeUID),
		extractHostIPsFromURLs(hub.PeerURLs()),
	)
}

func hostInAgentPool(agentNodeUID, host string) bool {
	target := strings.TrimSpace(host)
	if !isUsableClusterIP(target) {
		return false
	}
	for _, ip := range tunnel.DefaultHub().HostIPs(agentNodeUID) {
		if strings.EqualFold(strings.TrimSpace(ip), target) {
			return true
		}
	}
	return false
}

// collectHealHostCandidates 返回除当前失败 Host 以外、按最优互通优先级排序的候选宿主机 IP 列表。
func collectHealHostCandidates(agentNodeUID, currentHost string) []string {
	hub := tunnel.DefaultHub()
	rawIPs := hub.HostIPs(agentNodeUID)
	best := pickAgentBestHostByUID(agentNodeUID)

	out := make([]string, 0, len(rawIPs)+1)
	seen := make(map[string]struct{}, len(rawIPs)+1)
	cur := strings.TrimSpace(currentHost)
	add := func(raw string) {
		ip := strings.TrimSpace(raw)
		if !isUsableClusterIP(ip) || strings.EqualFold(ip, cur) {
			return
		}
		if _, ok := seen[ip]; ok {
			return
		}
		seen[ip] = struct{}{}
		out = append(out, ip)
	}
	add(best)
	for _, ip := range rawIPs {
		add(ip)
	}
	return out
}

// replaceHostPortInDSN 安全替换 DSN（支持单条与逗号分隔多节点）中的指定 host:port 片段，保持账号密码与查询参数不变。
func replaceHostPortInDSN(rawDSN, oldHost string, oldPort int, newHost string, newPort int) string {
	oldHP := net.JoinHostPort(strings.TrimSpace(oldHost), strconv.Itoa(oldPort))
	newHP := net.JoinHostPort(strings.TrimSpace(newHost), strconv.Itoa(newPort))
	if oldHP == "" || newHP == "" || strings.EqualFold(oldHP, newHP) {
		return rawDSN
	}
	parts := strings.Split(rawDSN, ",")
	for i, part := range parts {
		if strings.Contains(part, "@"+oldHP) {
			parts[i] = strings.Replace(part, "@"+oldHP, "@"+newHP, 1)
		} else if strings.Contains(part, "://"+oldHP) {
			parts[i] = strings.Replace(part, "://"+oldHP, "://"+newHP, 1)
		} else if strings.EqualFold(strings.TrimSpace(part), oldHP) {
			parts[i] = newHP
		}
	}
	return strings.Join(parts, ",")
}
