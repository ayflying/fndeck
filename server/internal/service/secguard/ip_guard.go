package secguard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

// BanRecord 表示一条当前生效的临时封禁记录（自动封禁或管理员手动临时封禁）。
type BanRecord struct {
	IP           string `json:"ip"`
	Reason       string `json:"reason"`
	BannedAt     string `json:"banned_at"`
	ExpiresAt    string `json:"expires_at"`
	RemainingSec int64  `json:"remaining_sec"`
}

// BlockDecision 描述一次安全防护检查的拦截结论（nil 表示放行）。
type BlockDecision struct {
	HTTPStatus int
	Code       string
	Message    string
}

const (
	redisBanIndexKey = "fnd:sec:ban_index"
)

var (
	// incrWithTTLScript 原子累加计数并在首次写入时设置过期时间。
	incrWithTTLScript = redis.NewScript(`
local current = redis.call("INCRBY", KEYS[1], tonumber(ARGV[1]))
if current == tonumber(ARGV[1]) then
	redis.call("EXPIRE", KEYS[1], tonumber(ARGV[2]))
end
return current
`)

	localGuardMu sync.Mutex
	localIPQPS   = make(map[string]localCounter)
	localStrikes = make(map[string]localCounter)
	localBans    = make(map[string]localBanEntry)
)

type localCounter struct {
	count     int64
	expiresAt time.Time
}

type localBanEntry struct {
	record    BanRecord
	expiresAt time.Time
}

// suspiciousExactPaths 命中即判为漏洞探测的精确敏感路径（小写比较）。
var suspiciousExactPaths = map[string]struct{}{
	"/.env":                  {},
	"/.env.local":            {},
	"/.env.production":       {},
	"/.env.bak":              {},
	"/.git/config":           {},
	"/.git/head":             {},
	"/.svn/entries":          {},
	"/.ds_store":             {},
	"/.aws/credentials":      {},
	"/wp-login.php":          {},
	"/xmlrpc.php":            {},
	"/phpmyadmin":            {},
	"/pma":                   {},
	"/server-status":         {},
	"/actuator/env":          {},
	"/actuator/heapdump":     {},
	"/config.php":            {},
	"/boaform/admin/formlogin": {},
}

// suspiciousPathPrefixes 命中即判为漏洞探测的路径前缀（小写比较）。
var suspiciousPathPrefixes = []string{
	"/.git/",
	"/.svn/",
	"/.hg/",
	"/.aws/",
	"/wp-admin/",
	"/wp-includes/",
	"/wp-content/",
	"/phpmyadmin/",
	"/cgi-bin/",
}

// IsSuspiciousScanPath 判断请求路径是否为互联网常见的恶意扫描/敏感文件探测路径。
func IsSuspiciousScanPath(rawPath string) bool {
	p := strings.ToLower(strings.TrimSpace(rawPath))
	if p == "" || p == "/" {
		return false
	}
	if _, ok := suspiciousExactPaths[p]; ok {
		return true
	}
	for _, pref := range suspiciousPathPrefixes {
		if strings.HasPrefix(p, pref) {
			return true
		}
	}
	return false
}

// IsBypassPath 判断是否为绝不能被安全限流/自动封禁阻断的内部或探活路径。
func IsBypassPath(rawPath string) bool {
	p := strings.TrimSpace(rawPath)
	switch {
	case p == "/health",
		p == "/agent/connect",
		p == "/gateway/connect",
		p == "/internal/peer/control",
		p == "/internal/artifacts/download":
		return true
	default:
		return false
	}
}

// CheckRequest 在网关最外层对每个外部 HTTP 请求执行来源 IP 安全检查：
// 1. 内部/探活路径直接放行；
// 2. 白名单永久放行；
// 3. 手动黑名单与自动临时封禁直接返回 403；
// 4. 常见漏洞扫描路径直接拦截并加重记异常分；
// 5. 单 IP 分布式 QPS 限流超限返回 429 并累计异常分。
func CheckRequest(ctx context.Context, req *http.Request) (clientIP string, decision *BlockDecision) {
	if req == nil {
		return "", nil
	}
	clientIP = ExtractRealClientIP(req)
	if IsBypassPath(req.URL.Path) {
		return clientIP, nil
	}

	cfg := CurrentConfig()
	if !cfg.Enabled || clientIP == "" {
		return clientIP, nil
	}
	if IsWhitelisted(clientIP) {
		return clientIP, nil
	}
	if IsBlacklisted(clientIP) {
		return clientIP, &BlockDecision{
			HTTPStatus: http.StatusForbidden,
			Code:       "SEC_IP_BLACKLISTED",
			Message:    "来源 IP 已被列入平台黑名单",
		}
	}
	if ban, ok := GetActiveBan(ctx, clientIP); ok {
		return clientIP, &BlockDecision{
			HTTPStatus: http.StatusForbidden,
			Code:       "SEC_IP_TEMP_BANNED",
			Message:    fmt.Sprintf("来源 IP 因异常访问已被临时封禁（剩余约 %d 秒）", ban.RemainingSec),
		}
	}
	if cfg.BlockSuspiciousScan && IsSuspiciousScanPath(req.URL.Path) {
		RecordAnomaly(ctx, clientIP, "scan:"+req.URL.Path, 5)
		return clientIP, &BlockDecision{
			HTTPStatus: http.StatusNotFound,
			Code:       "SEC_SUSPICIOUS_SCAN",
			Message:    "目标资源不存在",
		}
	}
	if cfg.IPPerSecQPS > 0 && !AllowIPQPS(ctx, clientIP, cfg.IPPerSecQPS) {
		RecordAnomaly(ctx, clientIP, "ip_qps_limit", 1)
		return clientIP, &BlockDecision{
			HTTPStatus: http.StatusTooManyRequests,
			Code:       "SEC_IP_RATE_LIMIT",
			Message:    "请求过于频繁，请稍后再试",
		}
	}
	return clientIP, nil
}

// AllowIPQPS 按来源 IP 执行分布式秒级限流（允许短时 2 倍突刺，优先 Redis，失败时降级本地内存）。
func AllowIPQPS(ctx context.Context, ip string, qps int) bool {
	if qps <= 0 || ip == "" {
		return true
	}
	burst := int64(qps * 2)
	sec := time.Now().Unix()
	if rc := redisclient.Default(); rc != nil {
		key := fmt.Sprintf("fnd:sec:qps:{%s}:%d", ip, sec)
		rCtx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
		val, err := incrWithTTLScript.Run(rCtx, rc, []string{key}, 1, 3).Int64()
		cancel()
		if err == nil {
			return val <= burst
		}
	}

	now := time.Now()
	localGuardMu.Lock()
	defer localGuardMu.Unlock()
	evictExpiredCounters(localIPQPS, now, 16384)
	cur := localIPQPS[ip]
	if now.After(cur.expiresAt) {
		cur = localCounter{count: 0, expiresAt: now.Add(time.Second)}
	}
	cur.count++
	localIPQPS[ip] = cur
	return cur.count <= burst
}

// RecordAnomaly 为来源 IP 累计异常分（429 限流、泛域名 404 穿透、冷启动洪峰、漏洞路径扫描），
// 窗口内积分达到阈值后自动写入临时封禁名单。
func RecordAnomaly(ctx context.Context, ip, reason string, weight int) {
	if ip == "" || weight <= 0 {
		return
	}
	cfg := CurrentConfig()
	if !cfg.Enabled || !cfg.AutoBanEnabled || cfg.AutoBanThreshold <= 0 {
		return
	}
	if IsWhitelisted(ip) {
		return
	}

	var score int64
	usedRedis := false
	if rc := redisclient.Default(); rc != nil {
		key := fmt.Sprintf("fnd:sec:strike:{%s}", ip)
		rCtx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
		val, err := incrWithTTLScript.Run(rCtx, rc, []string{key}, weight, cfg.AutoBanWindowSec).Int64()
		cancel()
		if err == nil {
			score = val
			usedRedis = true
		}
	}

	if !usedRedis {
		now := time.Now()
		localGuardMu.Lock()
		evictExpiredCounters(localStrikes, now, 16384)
		cur := localStrikes[ip]
		if now.After(cur.expiresAt) {
			cur = localCounter{count: 0, expiresAt: now.Add(time.Duration(cfg.AutoBanWindowSec) * time.Second)}
		}
		cur.count += int64(weight)
		localStrikes[ip] = cur
		score = cur.count
		localGuardMu.Unlock()
	}

	if score >= int64(cfg.AutoBanThreshold) {
		BanIPTemporary(ctx, ip, reason, cfg.AutoBanDurationSec)
	}
}

// BanIPTemporary 将指定 IP 写入临时封禁名单（支持多副本 Redis 共享 + 本地内存降级），并触发联防广播钩子。
func BanIPTemporary(ctx context.Context, ip, reason string, durationSec int) {
	banIPInternal(ctx, ip, reason, durationSec, true)
}

func banIPInternal(ctx context.Context, ip, reason string, durationSec int, emitHook bool) {
	ip = stripPort(ip)
	if ip == "" || IsWhitelisted(ip) {
		return
	}
	if durationSec <= 0 {
		durationSec = 900
	}
	now := time.Now()
	exp := now.Add(time.Duration(durationSec) * time.Second)
	rec := BanRecord{
		IP:           ip,
		Reason:       strings.TrimSpace(reason),
		BannedAt:     now.Format("2006-01-02 15:04:05"),
		ExpiresAt:    exp.Format("2006-01-02 15:04:05"),
		RemainingSec: int64(durationSec),
	}
	if rec.Reason == "" {
		rec.Reason = "anomaly_auto_ban"
	}

	if rc := redisclient.Default(); rc != nil {
		raw, _ := json.Marshal(rec)
		rCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		pipe := rc.Pipeline()
		pipe.Set(rCtx, banKey(ip), string(raw), time.Duration(durationSec)*time.Second)
		pipe.SAdd(rCtx, redisBanIndexKey, ip)
		_, _ = pipe.Exec(rCtx)
		cancel()
	}

	localGuardMu.Lock()
	evictExpiredBans(localBans, now, 16384)
	localBans[ip] = localBanEntry{record: rec, expiresAt: exp}
	localGuardMu.Unlock()

	if emitHook {
		emitBanHook(ip, rec.Reason, exp)
	}
}

// GetActiveBan 查询单个 IP 当前是否处于临时封禁期。
func GetActiveBan(ctx context.Context, ip string) (*BanRecord, bool) {
	if ip == "" {
		return nil, false
	}
	if rc := redisclient.Default(); rc != nil {
		rCtx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
		pipe := rc.Pipeline()
		getCmd := pipe.Get(rCtx, banKey(ip))
		ttlCmd := pipe.TTL(rCtx, banKey(ip))
		_, err := pipe.Exec(rCtx)
		cancel()
		if err == nil {
			var rec BanRecord
			if json.Unmarshal([]byte(getCmd.Val()), &rec) == nil {
				rem := int64(ttlCmd.Val().Seconds())
				if rem < 1 {
					rem = 1
				}
				rec.RemainingSec = rem
				return &rec, true
			}
		} else if err == redis.Nil {
			return nil, false
		}
	}

	now := time.Now()
	localGuardMu.Lock()
	defer localGuardMu.Unlock()
	ent, ok := localBans[ip]
	if !ok {
		return nil, false
	}
	if now.After(ent.expiresAt) {
		delete(localBans, ip)
		return nil, false
	}
	rec := ent.record
	rec.RemainingSec = remainingSeconds(ent.expiresAt)
	return &rec, true
}

// ListActiveBans 返回当前全部生效中的临时封禁记录（按剩余时长降序），并自动清理已过期索引。
func ListActiveBans(ctx context.Context) []BanRecord {
	if rc := redisclient.Default(); rc != nil {
		rCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		ips, err := rc.SMembers(rCtx, redisBanIndexKey).Result()
		cancel()
		if err == nil {
			out := make([]BanRecord, 0, len(ips))
			stale := make([]any, 0)
			for _, ip := range ips {
				if rec, ok := GetActiveBan(ctx, ip); ok {
					out = append(out, *rec)
				} else {
					stale = append(stale, ip)
				}
			}
			if len(stale) > 0 {
				cCtx, cCancel := context.WithTimeout(ctx, 800*time.Millisecond)
				_ = rc.SRem(cCtx, redisBanIndexKey, stale...).Err()
				cCancel()
			}
			sort.Slice(out, func(i, j int) bool { return out[i].RemainingSec > out[j].RemainingSec })
			return out
		}
	}

	now := time.Now()
	localGuardMu.Lock()
	defer localGuardMu.Unlock()
	out := make([]BanRecord, 0, len(localBans))
	for ip, ent := range localBans {
		if now.After(ent.expiresAt) {
			delete(localBans, ip)
			continue
		}
		rec := ent.record
		rec.RemainingSec = remainingSeconds(ent.expiresAt)
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RemainingSec > out[j].RemainingSec })
	return out
}

// UnbanIP 立即解除单个 IP（或传 "*" 解除全部）临时封禁，并清零其异常累计积分。
func UnbanIP(ctx context.Context, targetIP string) int {
	targetIP = strings.TrimSpace(targetIP)
	if targetIP == "" {
		return 0
	}
	removed := 0
	if targetIP == "*" {
		if rc := redisclient.Default(); rc != nil {
			rCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			ips, err := rc.SMembers(rCtx, redisBanIndexKey).Result()
			if err == nil {
				pipe := rc.Pipeline()
				for _, ip := range ips {
					pipe.Del(rCtx, banKey(ip), fmt.Sprintf("fnd:sec:strike:{%s}", ip))
				}
				pipe.Del(rCtx, redisBanIndexKey)
				_, _ = pipe.Exec(rCtx)
				removed = len(ips)
			}
			cancel()
		}
		localGuardMu.Lock()
		if len(localBans) > removed {
			removed = len(localBans)
		}
		localBans = make(map[string]localBanEntry)
		localStrikes = make(map[string]localCounter)
		localGuardMu.Unlock()
		emitUnbanHook("*")
		return removed
	}

	ip := stripPort(targetIP)
	if rc := redisclient.Default(); rc != nil {
		rCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
		pipe := rc.Pipeline()
		delCmd := pipe.Del(rCtx, banKey(ip), fmt.Sprintf("fnd:sec:strike:{%s}", ip))
		pipe.SRem(rCtx, redisBanIndexKey, ip)
		_, _ = pipe.Exec(rCtx)
		cancel()
		if delCmd.Val() > 0 {
			removed = 1
		}
	}
	localGuardMu.Lock()
	if _, ok := localBans[ip]; ok {
		delete(localBans, ip)
		removed = 1
	}
	delete(localStrikes, ip)
	localGuardMu.Unlock()
	if ip != "" {
		emitUnbanHook(ip)
	}
	return removed
}

// ResetLocalStateForTest 清空进程内安全防护本地状态（仅单元测试使用）。
func ResetLocalStateForTest() {
	localGuardMu.Lock()
	localIPQPS = make(map[string]localCounter)
	localStrikes = make(map[string]localCounter)
	localBans = make(map[string]localBanEntry)
	localGuardMu.Unlock()

	coldStartMu.Lock()
	poolWakingApps = make(map[int64]map[int64]int)
	localColdIPMin = make(map[string]localCounter)
	coldStartMu.Unlock()
}

func banKey(ip string) string {
	return fmt.Sprintf("fnd:sec:ban:{%s}", ip)
}

// remainingSeconds 计算封禁过期时间距离当前的剩余秒数（不足 1 秒按 1 秒展示，供多处统一复用）。
func remainingSeconds(exp time.Time) int64 {
	rem := int64(time.Until(exp).Seconds())
	if rem < 1 {
		return 1
	}
	return rem
}

// evictExpiredCounters 在本地限流/异常计数表超过阈值时清理过期键，防止随机源 IP 攻击撑爆内存。
func evictExpiredCounters(m map[string]localCounter, now time.Time, threshold int) {
	if len(m) <= threshold {
		return
	}
	for k, v := range m {
		if now.After(v.expiresAt) {
			delete(m, k)
		}
	}
}

// evictExpiredBans 在本地封禁表超过阈值时清理已过期的封禁记录。
func evictExpiredBans(m map[string]localBanEntry, now time.Time, threshold int) {
	if len(m) <= threshold {
		return
	}
	for k, v := range m {
		if now.After(v.expiresAt) {
			delete(m, k)
		}
	}
}
