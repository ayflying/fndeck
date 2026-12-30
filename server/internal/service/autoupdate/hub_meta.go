package autoupdate

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/selfupdate"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

// HubNodeMeta 描述管理员为单个 Hub 控制面节点保存的可编辑元数据与持久化排空状态。
// 保存在主库 system_settings（hub_nodes_meta），并通过集群事件总线秒级同步至全部在线 Hub 副本。
type HubNodeMeta struct {
	DisplayHostname string `json:"display_hostname,omitempty"`
	Region          string `json:"region,omitempty"`
	Note            string `json:"note,omitempty"`
	Draining        bool   `json:"draining,omitempty"`
}

var (
	hubMetaMu  sync.RWMutex
	hubMetaMap = make(map[string]HubNodeMeta)
)

// NormalizeHubID 规整 Hub 实例唯一标识，避免尾部斜杠差异导致元数据键不匹配。
func NormalizeHubID(id string) string {
	return strings.TrimRight(strings.TrimSpace(id), "/")
}

// ApplyHubNodesMeta 原子刷新本进程内存中的 Hub 节点元数据缓存，并同步本实例的管理员排空状态。
// 当集群其他副本切换了本实例排空状态时，本函数会在收到广播后立即更新 /health 503 标记并刷新 Redis 心跳。
func ApplyHubNodesMeta(meta map[string]HubNodeMeta) {
	copied := make(map[string]HubNodeMeta, len(meta))
	for rawID, item := range meta {
		id := NormalizeHubID(rawID)
		if id == "" {
			continue
		}
		copied[id] = HubNodeMeta{
			DisplayHostname: strings.TrimSpace(item.DisplayHostname),
			Region:          strings.TrimSpace(item.Region),
			Note:            strings.TrimSpace(item.Note),
			Draining:        item.Draining,
		}
	}

	hubMetaMu.Lock()
	hubMetaMap = copied
	hubMetaMu.Unlock()

	selfID := NormalizeHubID(currentHubInstanceID())
	wantDraining := copied[selfID].Draining
	prev := hubAdminDraining.Swap(wantDraining)
	if wantDraining {
		hubConsensusMu.Lock()
		hubConsensusSince = time.Time{}
		hubConsensusMu.Unlock()
	}
	if prev != wantDraining {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		publishHubRegistryOnce(ctx)
	}
}

// GetHubNodeMeta 读取指定 Hub 实例的管理员自定义元数据副本。
func GetHubNodeMeta(id string) (HubNodeMeta, bool) {
	key := NormalizeHubID(id)
	if key == "" {
		return HubNodeMeta{}, false
	}
	hubMetaMu.RLock()
	item, ok := hubMetaMap[key]
	hubMetaMu.RUnlock()
	return item, ok
}

// SnapshotHubNodesMeta 返回当前全部已缓存 Hub 节点元数据的浅拷贝。
func SnapshotHubNodesMeta() map[string]HubNodeMeta {
	hubMetaMu.RLock()
	defer hubMetaMu.RUnlock()
	out := make(map[string]HubNodeMeta, len(hubMetaMap))
	for k, v := range hubMetaMap {
		out[k] = v
	}
	return out
}

// DeleteHubInstanceFromRedis 从共享 Redis 中移除指定 Hub 副本的成员键与存活键，用于立即清理已下线节点记录。
func DeleteHubInstanceFromRedis(ctx context.Context, id string) error {
	rawID := strings.TrimSpace(id)
	normID := NormalizeHubID(id)
	if normID == "" {
		return nil
	}
	rc := redisclient.Default()
	if rc == nil {
		return nil
	}
	keys := []string{
		hubMemberKeyPrefix + normID,
		hubLiveKeyPrefix + normID,
	}
	if rawID != "" && rawID != normID {
		keys = append(keys, hubMemberKeyPrefix+rawID, hubLiveKeyPrefix+rawID)
	}
	rCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := rc.Del(rCtx, keys...).Err(); err != nil {
		return gerror.Wrap(err, "清理 Redis 中 Hub 节点记录失败")
	}
	return nil
}

// overlayHubMeta 将持久化元数据叠加到单个 Hub 实例视图上，保持原始系统主机名不丢失。
func overlayHubMeta(inst HubInstanceInfo) HubInstanceInfo {
	if strings.TrimSpace(inst.SystemHostname) == "" {
		inst.SystemHostname = strings.TrimSpace(inst.Hostname)
	}
	if meta, ok := GetHubNodeMeta(inst.ID); ok {
		if meta.DisplayHostname != "" {
			inst.Hostname = meta.DisplayHostname
		}
		if meta.Region != "" {
			inst.Region = meta.Region
		}
		if meta.Note != "" {
			inst.Note = meta.Note
		}
		if meta.Draining {
			inst.Draining = true
		}
	}
	if strings.TrimSpace(inst.Hostname) == "" {
		inst.Hostname = inst.SystemHostname
	}
	return inst
}

// resolveLatestHubVersion 在集群所有在线 Hub 中选举最新版本与构建提交号，供前端统一展示“最新版本”与“可更新”状态。
// 优先按语义化版本号降序；版本号一致但 Commit 不同时优先取启动时间更新（刚发布升级）的在线副本。
func resolveLatestHubVersion(self HubInstanceInfo, instances []HubInstanceInfo) (string, string) {
	bestVer := strings.TrimSpace(self.Version)
	bestCommit := strings.TrimSpace(self.Commit)
	bestStarted := parseRFC3339OrZero(self.StartedAt)

	for _, inst := range instances {
		if !inst.Online || strings.TrimSpace(inst.Version) == "" {
			continue
		}
		cmp := compareSemverDesc(inst.Version, bestVer)
		if cmp > 0 {
			bestVer = strings.TrimSpace(inst.Version)
			bestCommit = strings.TrimSpace(inst.Commit)
			bestStarted = parseRFC3339OrZero(inst.StartedAt)
			continue
		}
		if cmp == 0 && strings.TrimSpace(inst.Commit) != "" {
			if bestCommit == "" {
				bestCommit = strings.TrimSpace(inst.Commit)
				bestStarted = parseRFC3339OrZero(inst.StartedAt)
				continue
			}
			if !strings.EqualFold(inst.Commit, bestCommit) {
				ts := parseRFC3339OrZero(inst.StartedAt)
				if ts.After(bestStarted) {
					bestCommit = strings.TrimSpace(inst.Commit)
					bestStarted = ts
				}
			}
		}
	}
	return bestVer, bestCommit
}

// markHubUpdateAvailability 按集群最新基准版本统一标注各 Hub 副本的 update_available 标记。
func markHubUpdateAvailability(instances []HubInstanceInfo, latestVer, latestCommit string) {
	for i := range instances {
		if !instances[i].Online {
			instances[i].UpdateAvailable = false
			continue
		}
		instances[i].UpdateAvailable = selfupdate.NeedsUpdate(
			instances[i].Version,
			instances[i].Commit,
			latestVer,
			latestCommit,
		)
	}
}

func parseRFC3339OrZero(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	return time.Time{}
}

// compareSemverDesc 比较两个语义化版本号，a > b 返回 1，a < b 返回 -1，相等返回 0。
func compareSemverDesc(a, b string) int {
	pa := parseSemverParts(a)
	pb := parseSemverParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] > pb[i] {
			return 1
		}
		if pa[i] < pb[i] {
			return -1
		}
	}
	return 0
}

func parseSemverParts(raw string) [3]int {
	var out [3]int
	s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	for i := 0; i < len(parts) && i < 3; i++ {
		if n, err := strconv.Atoi(parts[i]); err == nil && n > 0 {
			out[i] = n
		}
	}
	return out
}
