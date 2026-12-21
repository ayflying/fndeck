package node

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

const defaultFailoverGraceSec = 30

// FailoverGracePeriod 返回故障转移宽限期（默认 30 秒，可通过 FNDECK_FAILOVER_GRACE_SEC 调整），
// 防止算力节点短暂网络抖动（如 2~5 秒重连）误触发跨机漂移。
func FailoverGracePeriod() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("FNDECK_FAILOVER_GRACE_SEC")); raw != "" {
		if sec, err := strconv.Atoi(raw); err == nil && sec >= 0 {
			return time.Duration(sec) * time.Second
		}
	}
	return defaultFailoverGraceSec * time.Second
}

// IsNodeEligibleForFailover 判断离线节点是否已满足故障转移条件：
// 1. 节点处于 draining 维护态，立即允许漂移；
// 2. 节点离线时长超过宽限期（优先查隧道断线时间，进程重启后回落到数据库 UpdatedAt / LastHeartbeatAt）。
func (s *Service) IsNodeEligibleForFailover(n *entity.Nodes) bool {
	if n == nil {
		return false
	}
	if s.hub.IsOnline(n.NodeUid) {
		return false
	}
	if n.Status == consts.NodeStatusDraining {
		return true
	}
	grace := FailoverGracePeriod()
	if grace <= 0 {
		return true
	}
	now := time.Now()
	if offAt, ok := s.hub.OfflineSince(n.NodeUid); ok {
		return now.Sub(offAt) >= grace
	}
	// Hub 刚重启时内存中无 offlineSince，回落至数据库最近状态变更或心跳时间判定
	if n.UpdatedAt != nil && !n.UpdatedAt.IsZero() && now.Sub(n.UpdatedAt.Time) >= grace {
		return true
	}
	if n.LastHeartbeatAt != nil && !n.LastHeartbeatAt.IsZero() && now.Sub(n.LastHeartbeatAt.Time) >= grace {
		return true
	}
	return false
}

// SelectBestOnlineNode 在目标节点池内按「综合剩余资源 + 已绑定应用数」均衡挑选最优在线节点。
// excludeNodeID > 0 时排除指定故障/维护节点，strictOnline 为 true 时仅返回当前在线节点。
func (s *Service) SelectBestOnlineNode(ctx context.Context, poolID int64, excludeNodeID int64, strictOnline bool) (*entity.Nodes, error) {
	var allNodes []*entity.Nodes
	if err := dao.Nodes.Ctx(ctx).
		Where(do.Nodes{PoolId: poolID}).
		OrderAsc(dao.Nodes.Columns().Id).
		Scan(&allNodes); err != nil {
		return nil, err
	}

	online := make([]*entity.Nodes, 0, len(allNodes))
	fallback := make([]*entity.Nodes, 0, len(allNodes))
	for _, n := range allNodes {
		if excludeNodeID > 0 && n.Id == excludeNodeID {
			continue
		}
		if n.Status == consts.NodeStatusDraining {
			continue
		}
		if s.hub.IsOnline(n.NodeUid) {
			online = append(online, n)
		} else {
			fallback = append(fallback, n)
		}
	}

	if len(online) == 0 {
		if strictOnline || len(fallback) == 0 {
			return nil, nil
		}
		return fallback[0], nil
	}
	if len(online) == 1 {
		return online[0], nil
	}

	// 统计池内各在线节点当前绑定的应用数量，避免全部应用扎堆到第一台节点
	appCounts := countAppsByNodeInPool(ctx, poolID)
	return pickLowestLoadNode(online, appCounts), nil
}

func countAppsByNodeInPool(ctx context.Context, poolID int64) map[int64]int {
	counts := make(map[int64]int)
	var apps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).
		Fields(dao.Apps.Columns().AssignedNodeId).
		Where(do.Apps{PoolId: poolID}).
		Scan(&apps); err != nil {
		return counts
	}
	for _, a := range apps {
		if a.AssignedNodeId > 0 {
			counts[a.AssignedNodeId]++
		}
	}
	return counts
}

// pickLowestLoadNode 综合空闲内存、CPU 负载与已绑定应用数选出最优节点（纯函数便于单测）。
// 评分越高越优先：
// - 有真实心跳资源指标时：以可用内存（MB）与剩余 CPU 百分比为主权重，同时按绑定应用数适度扣分防止单机热点；
// - 均无指标时：退化为绑定应用数最少者优先（最小连接/最少应用均衡）。
func pickLowestLoadNode(candidates []*entity.Nodes, appCounts map[int64]int) *entity.Nodes {
	if len(candidates) == 0 {
		return nil
	}
	var (
		best      = candidates[0]
		bestScore = scoreNodeCandidate(candidates[0], appCounts[candidates[0].Id])
	)
	for _, n := range candidates[1:] {
		sc := scoreNodeCandidate(n, appCounts[n.Id])
		if sc > bestScore {
			best = n
			bestScore = sc
		}
	}
	return best
}

func scoreNodeCandidate(n *entity.Nodes, boundApps int) float64 {
	// 基础分按绑定应用数递减，确保无资源指标时严格按“最少应用”均衡分配
	baseScore := -float64(boundApps) * 100.0
	if n == nil || strings.TrimSpace(n.MetricsJson) == "" || n.MetricsJson == "{}" {
		return baseScore
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(n.MetricsJson), &m); err != nil || len(m) == 0 {
		return baseScore
	}
	memTotal := metricFloat(m, "mem_total_mb", "memory_total_mb")
	memUsed := metricFloat(m, "mem_used_mb", "memory_used_mb")
	memAvail := metricFloat(m, "mem_avail_mb", "mem_free_mb", "memory_free_mb")
	if memAvail <= 0 && memTotal > 0 && memUsed >= 0 && memTotal >= memUsed {
		memAvail = memTotal - memUsed
	}
	memPct := metricFloat(m, "mem_used_pct", "memory_percent", "mem_percent")
	cpuPct := metricFloat(m, "cpu_used_pct", "cpu_percent")

	// 若未提取到有效资源指标，退回纯应用计数均衡
	if memAvail <= 0 && memPct <= 0 && cpuPct <= 0 {
		return baseScore
	}
	// 每 512MB 空闲内存约等价 100 分，高 CPU/内存占用适当降权，同时叠加应用数防扎堆
	score := baseScore
	if memAvail > 0 {
		score += (memAvail / 512.0) * 100.0
	} else if memPct > 0 {
		score += (100.0 - memPct) * 5.0
	}
	if cpuPct > 0 {
		score -= cpuPct * 2.0
	}
	return score
}

func metricFloat(m map[string]any, keys ...string) float64 {
	for _, k := range keys {
		raw, ok := m[k]
		if !ok || raw == nil {
			continue
		}
		switch v := raw.(type) {
		case float64:
			return v
		case int64:
			return float64(v)
		case int:
			return float64(v)
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				return f
			}
		}
	}
	return 0
}
