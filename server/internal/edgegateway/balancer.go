package edgegateway

import (
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/gateway"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// RouteTarget 表示边缘网关为单次请求/长连接计算出的完整路由目标，
// 包含目标算力节点、可选指定副本标识（InstanceID）以及透传给 Agent 做同机多副本一致性哈希的粘性键（StickyKey）。
type RouteTarget struct {
	NodeUID    string
	InstanceID string
	StickyKey  string
	Backend    *tunnel.EdgeAppBackend
}

// BackendSelector 负责边缘网关多实例跨节点路由选型：
// 支持 least_conn（最少连接，默认）、round_robin（轮询）与 consistent_hash（按 room_id 等键粘性一致性哈希），
// 并在非粘性策略下支持同地域（region）节点亲和优先 + 跨区自动兜底。
type BackendSelector struct {
	mu       sync.Mutex
	rrCursor map[int64]*atomic.Uint64
}

func NewBackendSelector() *BackendSelector {
	return &BackendSelector{
		rrCursor: make(map[int64]*atomic.Uint64),
	}
}

// SelectBackend 兼容旧调用签名，返回最优目标算力节点与后端快照。
func (b *BackendSelector) SelectBackend(
	route *tunnel.EdgeAppRoute,
	r *http.Request,
	clientIP string,
	isReachable func(nodeUID string) bool,
) (string, *tunnel.EdgeAppBackend) {
	tgt := b.SelectRouteTarget(route, r, clientIP, "", isReachable)
	return tgt.NodeUID, tgt.Backend
}

// SelectRouteTarget 综合显式实例定向、同区亲和、一致性哈希粘性键与负载均衡，计算目标节点与副本路由参数。
// 安全与一致性设计边界：
//  1. 若请求携带 X-Fndeck-Instance / ?instance_id=<node_uid>/<instance_id>，仅当 node_uid 属于当前应用合法后端时生效，严防跨应用越权路由；
//  2. consistent_hash 故意不做 gatewayRegion 过滤，确保从华东/香港不同边缘网关接入同一 room_id 的玩家 100% 落到同一台节点与同一副本，彻底防跨区房间脑裂；
//  3. least_conn / round_robin 在配置了 gatewayRegion 且同区存在健康可达节点时优先本区就近转发，同区无健康节点时自动回退全局节点。
func (b *BackendSelector) SelectRouteTarget(
	route *tunnel.EdgeAppRoute,
	r *http.Request,
	clientIP string,
	gatewayRegion string,
	isReachable func(nodeUID string) bool,
) RouteTarget {
	if route == nil {
		return RouteTarget{}
	}

	explicitNode, explicitInst := gateway.ExtractTargetInstance(r)
	strategy := strings.ToLower(strings.TrimSpace(route.RoutingStrategy))
	stickyVal := ""
	if strategy == consts.RoutingConsistentHash {
		stickyVal = gateway.ExtractStickyKey(route.StickyKey, r, clientIP)
	}

	// 1. 显式定向到当前应用的某台合法算力节点（如 X-Fndeck-Instance: node-abc/r1）
	if explicitNode != "" {
		if bk, ok := findAuthorizedBackend(route, explicitNode); ok {
			cp := bk
			return RouteTarget{
				NodeUID:    cp.NodeUID,
				InstanceID: explicitInst,
				StickyKey:  stickyVal,
				Backend:    &cp,
			}
		}
	}

	candidates := collectHealthyBackends(route, isReachable)
	if len(candidates) == 0 {
		uid := strings.TrimSpace(route.AssignedNodeUID)
		return RouteTarget{
			NodeUID:    uid,
			InstanceID: explicitInst,
			StickyKey:  stickyVal,
		}
	}
	if len(candidates) == 1 {
		cp := candidates[0]
		return RouteTarget{
			NodeUID:    cp.NodeUID,
			InstanceID: explicitInst,
			StickyKey:  stickyVal,
			Backend:    &cp,
		}
	}

	switch strategy {
	case consts.RoutingConsistentHash:
		idx := gateway.JumpConsistentHash(gateway.HashString64(stickyVal), len(candidates))
		cp := candidates[idx]
		return RouteTarget{
			NodeUID:    cp.NodeUID,
			InstanceID: explicitInst,
			StickyKey:  stickyVal,
			Backend:    &cp,
		}

	case consts.RoutingRoundRobin:
		pool := preferSameRegionBackends(candidates, gatewayRegion)
		cur := b.nextRR(route.AppID)
		cp := pool[cur%uint64(len(pool))]
		return RouteTarget{
			NodeUID:    cp.NodeUID,
			InstanceID: explicitInst,
			Backend:    &cp,
		}

	default: // consts.RoutingLeastConn
		pool := preferSameRegionBackends(candidates, gatewayRegion)
		best := pool[0]
		bestScore := weightedLoadScore(best)
		for _, cand := range pool[1:] {
			sc := weightedLoadScore(cand)
			if sc < bestScore || (sc == bestScore && cand.NodeUID < best.NodeUID) {
				best = cand
				bestScore = sc
			}
		}
		cp := best
		return RouteTarget{
			NodeUID:    cp.NodeUID,
			InstanceID: explicitInst,
			Backend:    &cp,
		}
	}
}

// ExtractStickyKey 复用公共粘性键提取实现（保持对外导出兼容）。
func ExtractStickyKey(rule string, r *http.Request, clientIP string) string {
	return gateway.ExtractStickyKey(rule, r, clientIP)
}

func findAuthorizedBackend(route *tunnel.EdgeAppRoute, nodeUID string) (tunnel.EdgeAppBackend, bool) {
	target := strings.TrimSpace(nodeUID)
	if target == "" || route == nil {
		return tunnel.EdgeAppBackend{}, false
	}
	for _, bk := range route.Backends {
		if strings.TrimSpace(bk.NodeUID) == target {
			return bk, true
		}
	}
	if strings.TrimSpace(route.AssignedNodeUID) == target {
		return tunnel.EdgeAppBackend{NodeUID: target, Weight: 100}, true
	}
	return tunnel.EdgeAppBackend{}, false
}

// preferSameRegionBackends 在非粘性负载策略下优先筛选与当前边缘网关同地域的健康节点；
// 若网关未配置 region 或同地域无健康候选，原样返回全局健康集合作为兜底。
func preferSameRegionBackends(candidates []tunnel.EdgeAppBackend, gatewayRegion string) []tunnel.EdgeAppBackend {
	gwReg := strings.ToLower(strings.TrimSpace(gatewayRegion))
	if gwReg == "" || len(candidates) <= 1 {
		return candidates
	}
	same := make([]tunnel.EdgeAppBackend, 0, len(candidates))
	for _, bk := range candidates {
		if strings.ToLower(strings.TrimSpace(bk.Region)) == gwReg {
			same = append(same, bk)
		}
	}
	if len(same) > 0 {
		return same
	}
	return candidates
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
