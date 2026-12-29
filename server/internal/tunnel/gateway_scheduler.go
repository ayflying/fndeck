package tunnel

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/ayflying/fndeck/server/internal/service/secguard"
)

// pushSnapshotToGateway 向单台在线边缘网关推送最新路由、证书与安全策略全量快照。
// 当 force=false 时先比对内容 SHA-256 摘要，与上次已下发快照完全一致则直接跳过（0 字节发送），避免周期巡检空跑带宽。
func (gh *GatewayHub) pushSnapshotToGateway(gs *gatewaySession, force bool) {
	gh.mu.RLock()
	provider := gh.provider
	gh.mu.RUnlock()
	if provider == nil || gs == nil {
		return
	}
	snap, err := provider.BuildEdgeSnapshot(gs.gatewayUID)
	if err != nil || snap == nil {
		return
	}
	snap.PeerGateways = gh.PeerGatewayMap(gs.gatewayUID)
	snap.PeerSecret = DeriveEdgePeerSecret()

	hash := ComputeEdgeSnapshotHash(snap)
	if !force && hash != "" {
		gs.mu.RLock()
		prev := gs.lastSnapHash
		gs.mu.RUnlock()
		if prev == hash {
			RecordSkippedSnapshot()
			return
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if err = gh.callGateway(ctx, gs, GwCmdSyncSnapshot, snap); err == nil && hash != "" {
		gs.mu.Lock()
		gs.lastSnapHash = hash
		gs.mu.Unlock()
	}
}

// ScheduleSnapshotBroadcast 防抖触发一次全网路由快照推送（应用发版、改域名、改限流或安全策略变更时调用）。
func (gh *GatewayHub) ScheduleSnapshotBroadcast() {
	gh.snapMu.Lock()
	defer gh.snapMu.Unlock()
	if gh.snapTimer != nil {
		gh.snapTimer.Reset(snapshotPushDebounce)
		return
	}
	gh.snapTimer = time.AfterFunc(snapshotPushDebounce, func() {
		gh.snapMu.Lock()
		gh.snapTimer = nil
		gh.snapMu.Unlock()
		gh.PushSnapshotToAll()
	})
}

// PushSnapshotToAll 立即向全部在线边缘网关并发推送最新路由与配置快照。
func (gh *GatewayHub) PushSnapshotToAll() {
	gh.mu.RLock()
	targets := make([]*gatewaySession, 0, len(gh.sessions))
	for _, gs := range gh.sessions {
		if !gs.session.IsClosed() {
			targets = append(targets, gs)
		}
	}
	gh.mu.RUnlock()
	for _, gs := range targets {
		go gh.pushSnapshotToGateway(gs, false)
	}
}

// SetGatewayDraining 更新网关排空状态并即时通知目标网关（/health 秒变 503）及重新调度 Agent。
// 多 Hub 集群模式下若目标网关连接在远端副本，自动跨副本转发 GwCmdSetDraining。
func (gh *GatewayHub) SetGatewayDraining(gatewayUID string, draining bool) {
	uid := strings.TrimSpace(gatewayUID)
	gh.mu.RLock()
	gs := gh.sessions[uid]
	gh.mu.RUnlock()
	if gs != nil {
		gs.draining.Store(draining)
		gh.registerGatewayPeer(context.Background(), gs)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = gh.callGateway(ctx, gs, GwCmdSetDraining, SetDrainingPayload{Draining: draining})
		}()
	} else if peerURL := gh.FindGatewayOwnerPeer(context.Background(), uid); peerURL != "" {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			_ = gh.forwardGatewayControlToPeer(ctx, peerURL, uid, 5*time.Second, GwCmdSetDraining, SetDrainingPayload{Draining: draining}, nil)
		}()
	}
	go gh.ReconcileAllAgents(context.Background())
}

// UpdateGatewayMeta 在管理员编辑网关地址/权重/容量/分组后同步更新内存会话元信息并重新调度 Agent。
func (gh *GatewayHub) UpdateGatewayMeta(meta AssignedGateway, draining bool) {
	gh.mu.RLock()
	gs := gh.sessions[meta.GatewayUID]
	gh.mu.RUnlock()
	if gs != nil {
		gs.setManualMeta(meta)
		gs.draining.Store(draining)
	}
	go gh.ReconcileAllAgents(context.Background())
	gh.ScheduleSnapshotBroadcast()
}

// DisconnectGateway 主动断开并踢出指定网关（停用、重置令牌或删除时调用）。
func (gh *GatewayHub) DisconnectGateway(gatewayUID string) {
	gh.mu.Lock()
	gs := gh.sessions[gatewayUID]
	delete(gh.sessions, gatewayUID)
	gh.mu.Unlock()
	if gs != nil {
		_ = gs.session.Close()
	}
	go gh.ReconcileAllAgents(context.Background())
}

// ComputeAssignedGatewaysForNode 按“同地域亲和优先 → 权重降序 → 活跃连接升序”与 MaxAgents 容量上限，
// 为目标算力节点计算当前应接入的健康边缘网关清单（默认最多分配 4 台实现多活直连）。
// 若目标节点未配置 region 或同地域暂无在线网关，自动平滑回退到全局健康网关，确保单区/跨区容灾均不断流。
// 若目标节点已在某满载网关的连接清单中，则允许保留其既有席位，避免扩缩容抖动踢掉老连接。
func (gh *GatewayHub) ComputeAssignedGatewaysForNode(nodeUID string) []AssignedGateway {
	nodeRegion := gh.resolveNodeRegion(nodeUID)

	gh.mu.RLock()
	candidates := make([]*gatewaySession, 0, len(gh.sessions))
	for _, gs := range gh.sessions {
		if gs.session.IsClosed() || gs.draining.Load() {
			continue
		}
		meta := gs.getMeta()
		if strings.TrimSpace(meta.AgentWSURL) == "" {
			continue
		}
		// 严格执行 MaxAgents 容量保护：超限时仅放行已连入的老节点，拒绝为新节点继续超配
		if meta.MaxAgents > 0 && gs.connectedCount() >= meta.MaxAgents && !gs.hasNode(nodeUID) {
			continue
		}
		candidates = append(candidates, gs)
	}
	gh.mu.RUnlock()

	sort.Slice(candidates, func(i, j int) bool {
		mi, mj := candidates[i].getMeta(), candidates[j].getMeta()
		if nodeRegion != "" {
			ri := strings.ToLower(strings.TrimSpace(mi.Region))
			rj := strings.ToLower(strings.TrimSpace(mj.Region))
			sameI := ri == nodeRegion
			sameJ := rj == nodeRegion
			if sameI != sameJ {
				return sameI
			}
		}
		if mi.Weight != mj.Weight {
			return mi.Weight > mj.Weight
		}
		ci, cj := candidates[i].activeConns.Load(), candidates[j].activeConns.Load()
		if ci != cj {
			return ci < cj
		}
		return candidates[i].gatewayUID < candidates[j].gatewayUID
	})

	limit := defaultMaxGatewaysPerAgent
	if len(candidates) < limit {
		limit = len(candidates)
	}
	out := make([]AssignedGateway, 0, limit)
	for i := 0; i < limit; i++ {
		out = append(out, candidates[i].getMeta())
	}
	return out
}

// SyncAgentOnConnect 在算力节点 Agent 连上 Hub 时立刻下发专属边缘网关分配清单与当前全量联防封禁表。
func (gh *GatewayHub) SyncAgentOnConnect(ctx context.Context, nodeUID string) {
	if gh.agentHub == nil || strings.TrimSpace(nodeUID) == "" {
		return
	}
	gateways := gh.ComputeAssignedGatewaysForNode(nodeUID)
	ver := gh.schedVersion.Add(1)
	_ = gh.agentHub.callLocalControl(ctx, nodeUID, CmdSyncGateways, SyncGatewaysPayload{
		Version:  ver,
		Gateways: gateways,
	}, nil)

	activeBans := secguard.SnapshotActiveBans(ctx)
	if len(activeBans) > 0 {
		_ = gh.agentHub.callLocalControl(ctx, nodeUID, CmdSyncBanList, secguard.BanSyncPayload{
			FullSync: true,
			Bans:     activeBans,
		}, nil)
	}
}

// ReconcileAllAgents 向全部在线 Agent 推送各自最新的边缘网关分配列表，实现网关扩容/排空/宕机后的自动切流。
func (gh *GatewayHub) ReconcileAllAgents(ctx context.Context) {
	if gh.agentHub == nil {
		return
	}
	ver := gh.schedVersion.Add(1)
	for _, nodeUID := range gh.agentHub.OnlineLocalNodeUIDs() {
		gateways := gh.ComputeAssignedGatewaysForNode(nodeUID)
		payload := SyncGatewaysPayload{
			Version:  ver,
			Gateways: gateways,
		}
		go func(uid string, p SyncGatewaysPayload) {
			cCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			_ = gh.agentHub.callLocalControl(cCtx, uid, CmdSyncGateways, p, nil)
		}(nodeUID, payload)
	}
}
