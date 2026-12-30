package gatewaymgr

import (
	"context"
	"sort"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

// ConnectedAgentView 描述当前连入某台边缘网关的算力节点摘要。
type ConnectedAgentView struct {
	NodeId   int64  `json:"node_id"`
	NodeUid  string `json:"node_uid"`
	Name     string `json:"name"`
	PoolSlug string `json:"pool_slug"`
	Region   string `json:"region"`
	Status   string `json:"status"`
	Arch     string `json:"arch"`
}

// GatewayDetailView 描述单台边缘网关的完整运行详情、多 IP 候选地址与已连算力节点。
type GatewayDetailView struct {
	Gateway             GatewayView          `json:"gateway"`
	TunnelAlive         bool                 `json:"tunnel_alive"`
	EffectiveAgentWsUrl string               `json:"effective_agent_ws_url"`
	AgentWsSource       string               `json:"agent_ws_source"`
	EffectivePeerUrl    string               `json:"effective_peer_url"`
	ReportedPublicUrl   string               `json:"reported_public_url"`
	HostIps             []string             `json:"host_ips"`
	PendingLogs         int64                `json:"pending_logs"`
	DroppedLogs         int64                `json:"dropped_logs"`
	ActiveLongConns     int64                `json:"active_long_conns"`
	ConnectedAgents     []ConnectedAgentView `json:"connected_agents"`
}

// Detail 返回指定边缘入口网关的完整运行态、生效地址池与已连入算力节点清单。
func (s *Service) Detail(ctx context.Context, id int64) (*GatewayDetailView, error) {
	if err := requireSuperAdmin(ctx, false); err != nil {
		return nil, err
	}
	var row *entity.EdgeGateways
	if err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: id}).Scan(&row); err != nil || row == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标边缘网关不存在")
	}

	onlineSet := s.onlineSet()
	view := s.toGatewayView(row, onlineSet)
	tunnelAlive := s.gwHub != nil && s.gwHub.IsOnline(row.GatewayUid)

	effWS := strings.TrimSpace(row.AgentWsUrl)
	effSrc := ""
	if effWS != "" {
		effSrc = "manual"
	}
	effPeer := strings.TrimSpace(row.PeerUrl)
	repPub := strings.TrimSpace(row.PublicUrl)
	var hostIPs []string

	if effWS == "" {
		effWS = metricStringValue(view.Metrics, "effective_agent_ws_url")
		effSrc = metricStringValue(view.Metrics, "agent_ws_source")
	}
	if effPeer == "" {
		effPeer = metricStringValue(view.Metrics, "effective_peer_url")
	}
	if repPub == "" {
		repPub = metricStringValue(view.Metrics, "reported_public_url")
	}
	hostIPs = metricStringSlice(view.Metrics, "host_ips")

	var activeLongConns int64
	if s.gwHub != nil {
		activeLongConns = s.gwHub.GatewayActiveLongConns(row.GatewayUid)
	}

	// 优先读取实时会话中的已连 Agent UID 集合，多 Hub 场景自动回落读取心跳持久化的 node_uids。
	var nodeUIDs []string
	if s.gwHub != nil {
		nodeUIDs = s.gwHub.ConnectedNodeUIDs(row.GatewayUid)
	}
	if len(nodeUIDs) == 0 {
		nodeUIDs = metricStringSlice(view.Metrics, "node_uids")
	}
	sort.Strings(nodeUIDs)

	connectedAgents := resolveConnectedAgents(ctx, nodeUIDs)
	if hostIPs == nil {
		hostIPs = []string{}
	}

	return &GatewayDetailView{
		Gateway:             view,
		TunnelAlive:         tunnelAlive,
		EffectiveAgentWsUrl: effWS,
		AgentWsSource:       effSrc,
		EffectivePeerUrl:    effPeer,
		ReportedPublicUrl:   repPub,
		HostIps:             hostIPs,
		PendingLogs:         metricInt64Value(view.Metrics, "pending_logs"),
		DroppedLogs:         metricInt64Value(view.Metrics, "dropped_logs"),
		ActiveLongConns:     activeLongConns,
		ConnectedAgents:     connectedAgents,
	}, nil
}

func resolveConnectedAgents(ctx context.Context, nodeUIDs []string) []ConnectedAgentView {
	if len(nodeUIDs) == 0 {
		return []ConnectedAgentView{}
	}
	var nodes []*entity.Nodes
	_ = dao.Nodes.Ctx(ctx).WhereIn(dao.Nodes.Columns().NodeUid, nodeUIDs).Scan(&nodes)

	poolIDs := make([]int64, 0, len(nodes))
	seenPool := make(map[int64]bool, len(nodes))
	nodeByUID := make(map[string]*entity.Nodes, len(nodes))
	for _, n := range nodes {
		nodeByUID[n.NodeUid] = n
		if n.PoolId > 0 && !seenPool[n.PoolId] {
			seenPool[n.PoolId] = true
			poolIDs = append(poolIDs, n.PoolId)
		}
	}
	poolSlugByID := make(map[int64]string, len(poolIDs))
	if len(poolIDs) > 0 {
		var pools []*entity.NodePools
		if dao.NodePools.Ctx(ctx).WhereIn(dao.NodePools.Columns().Id, poolIDs).Scan(&pools) == nil {
			for _, p := range pools {
				poolSlugByID[p.Id] = p.Slug
			}
		}
	}

	out := make([]ConnectedAgentView, 0, len(nodeUIDs))
	for _, uid := range nodeUIDs {
		u := strings.TrimSpace(uid)
		if u == "" {
			continue
		}
		if n, ok := nodeByUID[u]; ok {
			status := n.Status
			if status == "" {
				status = consts.NodeStatusOnline
			}
			out = append(out, ConnectedAgentView{
				NodeId:   n.Id,
				NodeUid:  n.NodeUid,
				Name:     n.Name,
				PoolSlug: poolSlugByID[n.PoolId],
				Region:   n.Region,
				Status:   status,
				Arch:     n.Arch,
			})
		} else {
			out = append(out, ConnectedAgentView{
				NodeUid: u,
				Name:    u,
				Status:  consts.NodeStatusOnline,
			})
		}
	}
	return out
}

func metricStringValue(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

func metricInt64Value(m map[string]any, key string) int64 {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	default:
		return 0
	}
}

func metricStringSlice(m map[string]any, key string) []string {
	if m == nil {
		return nil
	}
	switch raw := m[key].(type) {
	case []string:
		return append([]string(nil), raw...)
	case []any:
		out := make([]string, 0, len(raw))
		for _, item := range raw {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	default:
		return nil
	}
}
