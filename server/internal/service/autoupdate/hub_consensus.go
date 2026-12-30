package autoupdate

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	hubMemberKeyPrefix    = "fnd:hub:member:"
	hubLiveKeyPrefix      = "fnd:hub:live:"
	hubMemberTTL          = 5 * time.Minute
	hubLiveTTL            = 25 * time.Second
	hubHeartbeatInterval  = 10 * time.Second
	defaultHubStableDur   = 20 * time.Second
)

// HubInstanceInfo 描述集群内单个 Hub 副本的在线、版本与直连隧道快照。
type HubInstanceInfo struct {
	ID                string   `json:"id"`
	Hostname          string   `json:"hostname,omitempty"`
	SystemHostname    string   `json:"system_hostname,omitempty"`
	Region            string   `json:"region,omitempty"`
	Note              string   `json:"note,omitempty"`
	PeerURL           string   `json:"peer_url,omitempty"`
	PeerURLs          []string `json:"peer_urls,omitempty"`
	Role              string   `json:"role,omitempty"`
	Version           string   `json:"version"`
	Commit            string   `json:"commit"`
	UpdateAvailable   bool     `json:"update_available,omitempty"`
	Draining          bool     `json:"draining"`
	Online            bool     `json:"online"`
	IsCurrent         bool     `json:"is_current,omitempty"`
	ConnectedAgents   int      `json:"connected_agents"`
	ConnectedGateways int      `json:"connected_gateways"`
	AgentUIDs         []string `json:"agent_uids,omitempty"`
	GatewayUIDs       []string `json:"gateway_uids,omitempty"`
	StartedAt         string   `json:"started_at,omitempty"`
	UpdatedAt         string   `json:"updated_at"`
}

// HubConsensusSummary 描述当前多 Hub 集群版本齐平状态，供自动更新门禁与控制台展示。
type HubConsensusSummary struct {
	ClusterMode   bool              `json:"cluster_mode"`
	Ready         bool              `json:"ready"`
	Expected      int               `json:"expected"`
	OnlineCount   int               `json:"online_count"`
	Aligned       bool              `json:"aligned"`
	LatestVersion string            `json:"latest_version,omitempty"`
	LatestCommit  string            `json:"latest_commit,omitempty"`
	Message       string            `json:"message"`
	Instances     []HubInstanceInfo `json:"instances"`
}

var (
	hubProcessStartedAt = time.Now()
	hubShutdownDraining atomic.Bool
	hubAdminDraining    atomic.Bool

	hubConsensusMu        sync.Mutex
	hubConsensusSince     time.Time
	hubConsensusStableDur = defaultHubStableDur

	// 供单元测试覆盖的多 Hub 共识检查钩子
	hubConsensusCheckFn func(ctx context.Context) (bool, string, HubConsensusSummary)
)

// IsHubDraining 返回当前 Hub 实例是否已进入停机或管理员手动排空态（/health 返回 503）。
func IsHubDraining() bool {
	return hubShutdownDraining.Load() || hubAdminDraining.Load()
}

// SetHubDraining 切换当前 Hub 实例的停机排空状态，并立即同步写入 Redis 令同集群其他 Hub 副本感知。
func SetHubDraining(draining bool) {
	hubShutdownDraining.Store(draining)
	if draining {
		hubConsensusMu.Lock()
		hubConsensusSince = time.Time{}
		hubConsensusMu.Unlock()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	publishHubRegistryOnce(ctx)
}

func currentHubInstanceID() string {
	if peerURL := tunnel.DefaultHub().PeerURL(); peerURL != "" {
		return peerURL
	}
	host, _ := os.Hostname()
	host = strings.TrimSpace(host)
	if host == "" {
		host = "hub"
	}
	return fmt.Sprintf("standalone:%s:%d", host, os.Getpid())
}

func expectedHubReplicas() int {
	raw := strings.TrimSpace(os.Getenv("FNDECK_HUB_REPLICAS"))
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func currentHubRole() string {
	role := strings.ToLower(strings.TrimSpace(os.Getenv("FNDECK_ROLE")))
	if role == "control" {
		return "control"
	}
	return "all"
}

func selfHubInstanceInfo(now time.Time) HubInstanceInfo {
	host, _ := os.Hostname()
	sysHost := strings.TrimSpace(host)
	agentUIDs := tunnel.DefaultHub().OnlineLocalNodeUIDs()
	gwUIDs := tunnel.DefaultGatewayHub().OnlineGatewayUIDs()
	info := HubInstanceInfo{
		ID:                currentHubInstanceID(),
		Hostname:          sysHost,
		SystemHostname:    sysHost,
		PeerURL:           tunnel.DefaultHub().PeerURL(),
		PeerURLs:          tunnel.DefaultHub().PeerURLs(),
		Role:              currentHubRole(),
		Version:           consts.CurrentVersion(),
		Commit:            consts.CurrentBuildCommit(),
		Draining:          IsHubDraining(),
		Online:            true,
		ConnectedAgents:   len(agentUIDs),
		ConnectedGateways: len(gwUIDs),
		AgentUIDs:         agentUIDs,
		GatewayUIDs:       gwUIDs,
		StartedAt:         hubProcessStartedAt.Format(time.RFC3339),
		UpdatedAt:         now.Format(time.RFC3339),
	}
	return overlayHubMeta(info)
}

func publishHubRegistryOnce(ctx context.Context) {
	rc := redisclient.Default()
	if rc == nil {
		return
	}
	if !tunnel.DefaultHub().ClusterMode() && expectedHubReplicas() <= 1 {
		return
	}
	info := selfHubInstanceInfo(time.Now())
	raw, err := json.Marshal(info)
	if err != nil {
		return
	}
	rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	pipe := rc.Pipeline()
	pipe.Set(rCtx, hubMemberKeyPrefix+info.ID, raw, hubMemberTTL)
	pipe.Set(rCtx, hubLiveKeyPrefix+info.ID, raw, hubLiveTTL)
	if _, pErr := pipe.Exec(rCtx); pErr != nil {
		g.Log().Debugf(ctx, "写入 Hub 集群成员心跳失败: %v", pErr)
	}
}

func runHubRegistryLoop(ctx context.Context) {
	publishHubRegistryOnce(ctx)
	ticker := time.NewTicker(hubHeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			publishHubRegistryOnce(ctx)
		}
	}
}

// CheckHubClusterConsensus 检查全部 Hub 副本是否已完成升级且版本完全一致并稳定在线。
func CheckHubClusterConsensus(ctx context.Context) (bool, string, HubConsensusSummary) {
	if hubConsensusCheckFn != nil {
		return hubConsensusCheckFn(ctx)
	}
	now := time.Now()
	self := selfHubInstanceInfo(now)
	expected := expectedHubReplicas()
	clusterMode := tunnel.DefaultHub().ClusterMode() || expected > 1

	if !clusterMode {
		selfCopy := self
		selfCopy.IsCurrent = true
		if self.Draining {
			summary := HubConsensusSummary{
				ClusterMode:   false,
				Ready:         false,
				Expected:      1,
				OnlineCount:   1,
				Aligned:       false,
				LatestVersion: selfCopy.Version,
				LatestCommit:  selfCopy.Commit,
				Message:       "当前 Hub 正在排空维护，暂缓下游滚动升级",
				Instances:     []HubInstanceInfo{selfCopy},
			}
			return false, summary.Message, summary
		}
		summary := HubConsensusSummary{
			ClusterMode:   false,
			Ready:         true,
			Expected:      1,
			OnlineCount:   1,
			Aligned:       true,
			LatestVersion: selfCopy.Version,
			LatestCommit:  selfCopy.Commit,
			Message:       fmt.Sprintf("单副本 Hub 已就绪（v%s）", strings.TrimPrefix(self.Version, "v")),
			Instances:     []HubInstanceInfo{selfCopy},
		}
		return true, summary.Message, summary
	}

	// 确保本机最新心跳已写入，避免刚启动瞬间尚未被扫描到
	publishHubRegistryOnce(ctx)

	members := loadHubInstancesFromRedis(ctx, hubMemberKeyPrefix)
	live := loadHubInstancesFromRedis(ctx, hubLiveKeyPrefix)

	hubConsensusMu.Lock()
	ready, nextSince, summary := evaluateHubConsensus(
		self,
		members,
		live,
		expected,
		now,
		hubConsensusSince,
		hubConsensusStableDur,
	)
	hubConsensusSince = nextSince
	hubConsensusMu.Unlock()
	summary.ClusterMode = true
	return ready, summary.Message, summary
}

// SnapshotHubCluster 返回当前 Hub 集群版本齐平视图，供控制台与 /health 展示。
func SnapshotHubCluster(ctx context.Context) HubConsensusSummary {
	_, _, summary := CheckHubClusterConsensus(ctx)
	return summary
}

func loadHubInstancesFromRedis(ctx context.Context, prefix string) []HubInstanceInfo {
	rc := redisclient.Default()
	if rc == nil {
		return nil
	}
	rCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	keys, err := redisclient.ScanAllKeys(rCtx, rc, prefix+"*")
	if err != nil || len(keys) == 0 {
		return nil
	}
	out := make([]HubInstanceInfo, 0, len(keys))
	for _, k := range keys {
		raw, gErr := rc.Get(rCtx, k).Bytes()
		if gErr != nil || len(raw) == 0 {
			continue
		}
		var info HubInstanceInfo
		if json.Unmarshal(raw, &info) == nil && info.ID != "" {
			out = append(out, info)
		}
	}
	return out
}

// evaluateHubConsensus 纯函数实现多 Hub 成员存活、非排空、版本齐平与稳定观测窗口校验。
func evaluateHubConsensus(
	self HubInstanceInfo,
	members []HubInstanceInfo,
	live []HubInstanceInfo,
	expected int,
	now time.Time,
	stableSince time.Time,
	stableDur time.Duration,
) (ready bool, nextStableSince time.Time, summary HubConsensusSummary) {
	liveMap := make(map[string]HubInstanceInfo, len(live)+1)
	for _, inst := range live {
		inst.Online = true
		liveMap[inst.ID] = inst
	}
	self.Online = true
	liveMap[self.ID] = self

	allMap := make(map[string]HubInstanceInfo, len(members)+len(liveMap))
	for _, inst := range members {
		if l, ok := liveMap[inst.ID]; ok {
			allMap[inst.ID] = l
		} else {
			inst.Online = false
			allMap[inst.ID] = inst
		}
	}
	for id, inst := range liveMap {
		allMap[id] = inst
	}

	instances := make([]HubInstanceInfo, 0, len(allMap))
	onlineCount := 0
	var offlineIDs []string
	var drainingIDs []string
	var mismatchMsg string

	for _, inst := range allMap {
		inst = overlayHubMeta(inst)
		inst.IsCurrent = inst.ID == self.ID
		instances = append(instances, inst)
		if !inst.Online {
			offlineIDs = append(offlineIDs, inst.ID)
			continue
		}
		onlineCount++
		if inst.Draining {
			drainingIDs = append(drainingIDs, inst.ID)
		}
		if inst.Version != self.Version || inst.Commit != self.Commit {
			if mismatchMsg == "" {
				mismatchMsg = fmt.Sprintf(
					"集群 Hub 版本尚未齐平（本机 %s/%s，副本 %s 为 %s/%s），等待全部 Hub 完成升级",
					self.Version, shortHash(self.Commit), inst.ID, inst.Version, shortHash(inst.Commit),
				)
			}
		}
	}
	sort.Slice(instances, func(i, j int) bool { return instances[i].ID < instances[j].ID })
	sort.Strings(offlineIDs)
	sort.Strings(drainingIDs)

	latestVer, latestCommit := resolveLatestHubVersion(self, instances)
	markHubUpdateAvailability(instances, latestVer, latestCommit)

	totalExpected := len(instances)
	if expected > totalExpected {
		totalExpected = expected
	}
	summary = HubConsensusSummary{
		ClusterMode:   true,
		Expected:      totalExpected,
		OnlineCount:   onlineCount,
		LatestVersion: latestVer,
		LatestCommit:  latestCommit,
		Instances:     instances,
	}

	if self.Draining {
		summary.Message = "当前 Hub 正在排空停机，暂缓下游滚动升级"
		return false, time.Time{}, summary
	}
	if len(offlineIDs) > 0 {
		summary.Message = fmt.Sprintf("等待集群 Hub 副本 %s 恢复上线（在线 %d/%d）", strings.Join(offlineIDs, ", "), onlineCount, totalExpected)
		return false, time.Time{}, summary
	}
	if expected > 0 && onlineCount < expected {
		summary.Message = fmt.Sprintf("等待全部预期 Hub 副本上线（当前在线 %d/%d）", onlineCount, expected)
		return false, time.Time{}, summary
	}
	if len(drainingIDs) > 0 {
		summary.Message = fmt.Sprintf("Hub 副本 %s 正在排空切换中，等待其升级完成", strings.Join(drainingIDs, ", "))
		return false, time.Time{}, summary
	}
	if mismatchMsg != "" {
		summary.Message = mismatchMsg
		return false, time.Time{}, summary
	}

	summary.Aligned = true
	// 单实例集群无需等待额外稳定窗
	if totalExpected <= 1 || stableDur <= 0 {
		summary.Ready = true
		summary.Message = fmt.Sprintf("全部 %d 台 Hub 已齐平（v%s）", onlineCount, strings.TrimPrefix(self.Version, "v"))
		return true, now, summary
	}

	if stableSince.IsZero() {
		nextStableSince = now
	} else {
		nextStableSince = stableSince
	}
	elapsed := now.Sub(nextStableSince)
	if elapsed < stableDur {
		remain := int((stableDur - elapsed + time.Second - 1) / time.Second)
		if remain < 1 {
			remain = 1
		}
		summary.Message = fmt.Sprintf("全部 %d 台 Hub 已对齐至 v%s，稳定观测中（约 %d 秒后放行下游滚动更新）",
			onlineCount, strings.TrimPrefix(self.Version, "v"), remain)
		return false, nextStableSince, summary
	}

	summary.Ready = true
	summary.Message = fmt.Sprintf("全部 %d 台 Hub 已齐平并稳定在线（v%s）", onlineCount, strings.TrimPrefix(self.Version, "v"))
	return true, nextStableSince, summary
}

func shortHash(commit string) string {
	c := strings.TrimSpace(commit)
	if len(c) > 7 {
		return c[:7]
	}
	if c == "" {
		return "-"
	}
	return c
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
