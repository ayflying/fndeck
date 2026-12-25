package secguard

import (
	"context"
	"strings"
	"sync"
	"time"
)

// BanSyncEntry 表示用于跨 Hub / 边缘网关 / Agent 全网联防同步的单条封禁记录。
type BanSyncEntry struct {
	IP            string `json:"ip"`
	Reason        string `json:"reason,omitempty"`
	ExpiresUnix   int64  `json:"expires_unix"`
	SourceGateway string `json:"source_gateway,omitempty"`
}

// BanSyncPayload 表示一次全量或增量联防封禁/解封广播载荷。
type BanSyncPayload struct {
	FullSync bool           `json:"full_sync,omitempty"`
	Bans     []BanSyncEntry `json:"bans,omitempty"`
	Unbans   []string       `json:"unbans,omitempty"`
}

var (
	banHookMu       sync.RWMutex
	onLocalBanFn    func(entry BanSyncEntry)
	onLocalUnbanFn  func(targetIP string)
	localSourceName string
)

// SetSyncHooks 注册本地清洗封禁与解封事件回调（用于边缘网关排队上报 Hub，或 Hub 触发全网联防广播）。
func SetSyncHooks(sourceName string, onBan func(entry BanSyncEntry), onUnban func(targetIP string)) {
	banHookMu.Lock()
	localSourceName = strings.TrimSpace(sourceName)
	onLocalBanFn = onBan
	onLocalUnbanFn = onUnban
	banHookMu.Unlock()
}

func emitBanHook(ip, reason string, exp time.Time) {
	banHookMu.RLock()
	fn := onLocalBanFn
	src := localSourceName
	banHookMu.RUnlock()
	if fn != nil {
		fn(BanSyncEntry{
			IP:            ip,
			Reason:        reason,
			ExpiresUnix:   exp.Unix(),
			SourceGateway: src,
		})
	}
}

func emitUnbanHook(targetIP string) {
	banHookMu.RLock()
	fn := onLocalUnbanFn
	banHookMu.RUnlock()
	if fn != nil {
		fn(targetIP)
	}
}

// IsIPBannedLocal 仅查进程内内存封禁表与静态黑名单（零网络 I/O，供纯边缘网关与 Agent 热路径 O(1) 拦截）。
func IsIPBannedLocal(rawIP string) (BanRecord, bool) {
	ip := stripPort(rawIP)
	if ip == "" || IsWhitelisted(ip) {
		return BanRecord{}, false
	}
	if IsBlacklisted(ip) {
		return BanRecord{IP: ip, Reason: "platform_blacklist", RemainingSec: 3600}, true
	}
	now := time.Now()
	localGuardMu.Lock()
	defer localGuardMu.Unlock()
	ent, ok := localBans[ip]
	if !ok {
		return BanRecord{}, false
	}
	if now.After(ent.expiresAt) {
		delete(localBans, ip)
		return BanRecord{}, false
	}
	rec := ent.record
	rem := int64(time.Until(ent.expiresAt).Seconds())
	if rem < 1 {
		rem = 1
	}
	rec.RemainingSec = rem
	return rec, true
}

// LocalBanCount 返回本进程当前生效的临时封禁 IP 总数（用于网关监控指标上报）。
func LocalBanCount() int {
	now := time.Now()
	localGuardMu.Lock()
	defer localGuardMu.Unlock()
	n := 0
	for ip, ent := range localBans {
		if now.After(ent.expiresAt) {
			delete(localBans, ip)
			continue
		}
		n++
	}
	return n
}

// ApplySyncedBanList 将 Hub 广播的全量或增量封禁/解封名单直接应用到本地内存表（绝不再触发上报钩子防循环）。
func ApplySyncedBanList(payload BanSyncPayload) {
	now := time.Now()
	localGuardMu.Lock()
	defer localGuardMu.Unlock()

	if payload.FullSync {
		localBans = make(map[string]localBanEntry, len(payload.Bans))
	}
	for _, rawIP := range payload.Unbans {
		ip := strings.TrimSpace(rawIP)
		if ip == "*" {
			localBans = make(map[string]localBanEntry)
			localStrikes = make(map[string]localCounter)
			continue
		}
		ip = stripPort(ip)
		if ip != "" {
			delete(localBans, ip)
			delete(localStrikes, ip)
		}
	}
	for _, item := range payload.Bans {
		ip := stripPort(item.IP)
		if ip == "" || IsWhitelisted(ip) {
			continue
		}
		exp := time.Unix(item.ExpiresUnix, 0)
		if !exp.After(now) {
			continue
		}
		if len(localBans) > 65536 {
			for k, v := range localBans {
				if now.After(v.expiresAt) {
					delete(localBans, k)
				}
			}
		}
		rem := int64(time.Until(exp).Seconds())
		if rem < 1 {
			rem = 1
		}
		reason := strings.TrimSpace(item.Reason)
		if reason == "" {
			reason = "edge_cluster_ban"
		}
		if item.SourceGateway != "" && !strings.Contains(reason, "@") {
			reason = reason + "@" + item.SourceGateway
		}
		localBans[ip] = localBanEntry{
			record: BanRecord{
				IP:           ip,
				Reason:       reason,
				BannedAt:     now.Format("2006-01-02 15:04:05"),
				ExpiresAt:    exp.Format("2006-01-02 15:04:05"),
				RemainingSec: rem,
			},
			expiresAt: exp,
		}
	}
}

// SnapshotActiveBans 导出 Hub 当前全部活跃封禁条目，供新接入的边缘网关或 Agent 做首次全量联防同步。
func SnapshotActiveBans(ctx context.Context) []BanSyncEntry {
	active := ListActiveBans(ctx)
	if len(active) == 0 {
		return nil
	}
	now := time.Now()
	out := make([]BanSyncEntry, 0, len(active))
	for _, rec := range active {
		if rec.RemainingSec <= 0 {
			continue
		}
		out = append(out, BanSyncEntry{
			IP:          rec.IP,
			Reason:      rec.Reason,
			ExpiresUnix: now.Add(time.Duration(rec.RemainingSec) * time.Second).Unix(),
		})
	}
	return out
}

// IngestEdgeBan 由 Hub 接收边缘网关清洗上报的单条封禁事件：遵守白名单、写入全局 Redis/内存并返回规范化条目供广播。
func IngestEdgeBan(ctx context.Context, entry BanSyncEntry) (BanSyncEntry, bool) {
	ip := stripPort(entry.IP)
	if ip == "" || IsWhitelisted(ip) {
		return BanSyncEntry{}, false
	}
	now := time.Now()
	durSec := int(entry.ExpiresUnix - now.Unix())
	if durSec <= 0 {
		cfg := CurrentConfig()
		durSec = cfg.AutoBanDurationSec
	}
	if durSec < 30 {
		durSec = 30
	}
	if durSec > 86400 {
		durSec = 86400
	}
	reason := strings.TrimSpace(entry.Reason)
	if reason == "" {
		reason = "edge_cc_scrub"
	}
	if entry.SourceGateway != "" && !strings.Contains(reason, "@") {
		reason = reason + "@" + entry.SourceGateway
	}
	banIPInternal(ctx, ip, reason, durSec, false)
	return BanSyncEntry{
		IP:            ip,
		Reason:        reason,
		ExpiresUnix:   now.Add(time.Duration(durSec) * time.Second).Unix(),
		SourceGateway: entry.SourceGateway,
	}, true
}
