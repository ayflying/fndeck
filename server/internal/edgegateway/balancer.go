package edgegateway

import (
	"hash/fnv"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// BackendSelector 负责边缘网关多实例跨节点路由选型：
// 支持 least_conn（最少连接，默认）、round_robin（轮询）与 consistent_hash（按 room_id 等键粘性一致性哈希）。
type BackendSelector struct {
	mu       sync.Mutex
	rrCursor map[int64]*atomic.Uint64
}

func NewBackendSelector() *BackendSelector {
	return &BackendSelector{
		rrCursor: make(map[int64]*atomic.Uint64),
	}
}

// SelectBackend 从应用的跨节点后端列表中选出最合适的一台健康算力节点。
// 自动优先过滤已排空（Draining）与当前不可达的节点；若全不可达则回退全部候选以便触发自愈/兜底转发。
func (b *BackendSelector) SelectBackend(
	route *tunnel.EdgeAppRoute,
	r *http.Request,
	clientIP string,
	isReachable func(nodeUID string) bool,
) (string, *tunnel.EdgeAppBackend) {
	if route == nil {
		return "", nil
	}
	candidates := collectHealthyBackends(route, isReachable)
	if len(candidates) == 0 {
		uid := strings.TrimSpace(route.AssignedNodeUID)
		return uid, nil
	}
	if len(candidates) == 1 {
		cp := candidates[0]
		return cp.NodeUID, &cp
	}

	strategy := strings.ToLower(strings.TrimSpace(route.RoutingStrategy))
	switch strategy {
	case consts.RoutingConsistentHash:
		key := ExtractStickyKey(route.StickyKey, r, clientIP)
		idx := jumpConsistentHash(hashString64(key), len(candidates))
		cp := candidates[idx]
		return cp.NodeUID, &cp

	case consts.RoutingRoundRobin:
		cur := b.nextRR(route.AppID)
		cp := candidates[cur%uint64(len(candidates))]
		return cp.NodeUID, &cp

	default: // consts.RoutingLeastConn
		best := candidates[0]
		bestScore := weightedLoadScore(best)
		for _, cand := range candidates[1:] {
			sc := weightedLoadScore(cand)
			if sc < bestScore || (sc == bestScore && cand.NodeUID < best.NodeUID) {
				best = cand
				bestScore = sc
			}
		}
		cp := best
		return cp.NodeUID, &cp
	}
}

// ExtractStickyKey 根据应用配置的粘性键规则提取哈希键：
// 支持 query:<参数名>、header:<请求头名>、cookie:<Cookie名>、client_ip（兜底）。
func ExtractStickyKey(rule string, r *http.Request, clientIP string) string {
	trimmed := strings.TrimSpace(rule)
	if r != nil && trimmed != "" {
		lower := strings.ToLower(trimmed)
		switch {
		case strings.HasPrefix(lower, "query:"):
			if v := strings.TrimSpace(r.URL.Query().Get(strings.TrimSpace(trimmed[6:]))); v != "" {
				return v
			}
		case strings.HasPrefix(lower, "header:"):
			if v := strings.TrimSpace(r.Header.Get(strings.TrimSpace(trimmed[7:]))); v != "" {
				return v
			}
		case strings.HasPrefix(lower, "cookie:"):
			if c, err := r.Cookie(strings.TrimSpace(trimmed[7:])); err == nil && strings.TrimSpace(c.Value) != "" {
				return strings.TrimSpace(c.Value)
			}
		}
	}
	if ip := strings.TrimSpace(clientIP); ip != "" {
		return ip
	}
	if r != nil {
		return r.RemoteAddr
	}
	return "default"
}

func collectHealthyBackends(route *tunnel.EdgeAppRoute, isReachable func(string) bool) []tunnel.EdgeAppBackend {
	if len(route.Backends) == 0 {
		if uid := strings.TrimSpace(route.AssignedNodeUID); uid != "" {
			return []tunnel.EdgeAppBackend{{NodeUID: uid, Weight: 100}}
		}
		return nil
	}
	var active []tunnel.EdgeAppBackend
	var fallback []tunnel.EdgeAppBackend
	for _, bk := range route.Backends {
		bk.NodeUID = strings.TrimSpace(bk.NodeUID)
		if bk.NodeUID == "" {
			continue
		}
		if bk.Weight <= 0 {
			bk.Weight = 100
		}
		fallback = append(fallback, bk)
		if bk.Draining {
			continue
		}
		if isReachable == nil || isReachable(bk.NodeUID) {
			active = append(active, bk)
		}
	}
	selected := active
	if len(selected) == 0 {
		selected = fallback
	}
	// 严格按 NodeUID 升序排序，确保一致性哈希在所有边缘网关上得到 100% 一致的节点桶索引
	sort.Slice(selected, func(i, j int) bool { return selected[i].NodeUID < selected[j].NodeUID })
	return selected
}

func weightedLoadScore(bk tunnel.EdgeAppBackend) float64 {
	w := bk.Weight
	if w <= 0 {
		w = 100
	}
	return float64(bk.ActiveConns+1) / float64(w)
}

func (b *BackendSelector) nextRR(appID int64) uint64 {
	b.mu.Lock()
	ctr := b.rrCursor[appID]
	if ctr == nil {
		ctr = &atomic.Uint64{}
		b.rrCursor[appID] = ctr
	}
	b.mu.Unlock()
	return ctr.Add(1) - 1
}

func hashString64(s string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return h.Sum64()
}

// jumpConsistentHash 实现 Google Jump Consistent Hash 算法：
// O(ln N) 时间、零额外内存、节点增删时仅迁移 1/N 的房间键，保证跨机游戏房间/会话极高命中稳定性。
func jumpConsistentHash(key uint64, numBuckets int) int {
	if numBuckets <= 1 {
		return 0
	}
	var b int64 = -1
	var j int64
	for j < int64(numBuckets) {
		b = j
		key = key*2862933555777941757 + 1
		j = int64(float64(b+1) * (float64(int64(1)<<31) / float64((key>>33)+1)))
	}
	return int(b)
}
