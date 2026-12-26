package tunnel

import (
	"context"
	"strings"
	"time"

	"github.com/ayflying/fndeck/server/internal/service/secguard"
)

// EnqueueBanBroadcast 将新清洗封禁的恶意 IP 压入防抖合批广播队列，
// 窗口内按 IP 去重后一次性广播给全网所有在线边缘网关与全部在线 Agent，防止 CC 洪峰引发广播风暴。
func (gh *GatewayHub) EnqueueBanBroadcast(entry secguard.BanSyncEntry) {
	ip := strings.TrimSpace(entry.IP)
	if ip == "" {
		return
	}
	gh.banMu.Lock()
	gh.pendingBan[ip] = entry
	delete(gh.pendingUnb, ip)
	gh.armBanBroadcastTimerLocked()
	gh.banMu.Unlock()
}

// EnqueueUnbanBroadcast 将管理员解封 IP（或 "*" 解除全部）压入防抖合批广播队列。
func (gh *GatewayHub) EnqueueUnbanBroadcast(targetIP string) {
	ip := strings.TrimSpace(targetIP)
	if ip == "" {
		return
	}
	gh.banMu.Lock()
	if ip == "*" {
		gh.pendingBan = make(map[string]secguard.BanSyncEntry)
	} else {
		delete(gh.pendingBan, ip)
	}
	gh.pendingUnb[ip] = struct{}{}
	gh.armBanBroadcastTimerLocked()
	gh.banMu.Unlock()
}

func (gh *GatewayHub) armBanBroadcastTimerLocked() {
	if gh.banTimer != nil {
		return
	}
	gh.banTimer = time.AfterFunc(banBroadcastDebounce, func() {
		gh.FlushBanBroadcastNow()
	})
}

// FlushBanBroadcastNow 立即冲刷待广播的封禁/解封批次至全部在线边缘网关与全部在线 Agent。
func (gh *GatewayHub) FlushBanBroadcastNow() {
	gh.banMu.Lock()
	if gh.banTimer != nil {
		gh.banTimer.Stop()
		gh.banTimer = nil
	}
	if len(gh.pendingBan) == 0 && len(gh.pendingUnb) == 0 {
		gh.banMu.Unlock()
		return
	}
	payload := secguard.BanSyncPayload{
		Bans:   make([]secguard.BanSyncEntry, 0, len(gh.pendingBan)),
		Unbans: make([]string, 0, len(gh.pendingUnb)),
	}
	for _, b := range gh.pendingBan {
		payload.Bans = append(payload.Bans, b)
	}
	for ip := range gh.pendingUnb {
		payload.Unbans = append(payload.Unbans, ip)
	}
	gh.pendingBan = make(map[string]secguard.BanSyncEntry)
	gh.pendingUnb = make(map[string]struct{})
	gh.banMu.Unlock()

	gh.broadcastBanPayload(payload)
}

func (gh *GatewayHub) broadcastBanPayload(payload secguard.BanSyncPayload) {
	if len(payload.Bans) == 0 && len(payload.Unbans) == 0 && !payload.FullSync {
		return
	}
	// 1. 广播给所有在线边缘网关（最外层防围攻）
	gh.mu.RLock()
	gateways := make([]*gatewaySession, 0, len(gh.sessions))
	for _, gs := range gh.sessions {
		if !gs.session.IsClosed() {
			gateways = append(gateways, gs)
		}
	}
	gh.mu.RUnlock()
	for _, gs := range gateways {
		go func(target *gatewaySession) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = gh.callGateway(ctx, target, GwCmdSyncBanList, payload)
		}(gs)
	}

	// 2. 同步广播给所有在线算力节点 Agent（隧道入口二次联防兜底）
	if gh.agentHub != nil {
		for _, nodeUID := range gh.agentHub.OnlineLocalNodeUIDs() {
			go func(uid string) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = gh.agentHub.callLocalControl(ctx, uid, CmdSyncBanList, payload, nil)
			}(nodeUID)
		}
	}
}
