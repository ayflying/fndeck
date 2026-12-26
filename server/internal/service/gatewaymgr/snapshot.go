package gatewaymgr

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/domaintls"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/service/staticsite"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// BuildEdgeSnapshot 为目标边缘网关构建完整的纯内存快照（路由、节点令牌哈希、静态清单、SNI 证书与安全策略）。
// 边缘网关热路径 100% 查此内存快照，实现零主库依赖且免疫随机子域名穿透攻击。
func (s *Service) BuildEdgeSnapshot(gatewayUID string) (*tunnel.EdgeSnapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var gwRec *entity.EdgeGateways
	_ = dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{GatewayUid: gatewayUID}).Scan(&gwRec)
	draining := gwRec != nil && gwRec.Draining
	gwRegion := ""
	if gwRec != nil {
		gwRegion = strings.TrimSpace(gwRec.Region)
	}

	wsMap, err := loadWorkspaceMap(ctx)
	if err != nil {
		return nil, err
	}
	nodeByID, nodeInfoMap, err := loadNodeMaps(ctx)
	if err != nil {
		return nil, err
	}
	staticByApp := loadActiveStaticMap(ctx)
	deploymentsByApp := loadAppDeploymentsMap(ctx, nodeByID)
	portsByApp := loadAppPortsMap(ctx)
	edgeApps, err := buildEdgeAppRoutes(ctx, wsMap, nodeByID, staticByApp, deploymentsByApp, portsByApp)
	if err != nil {
		return nil, err
	}
	customDomains, certs := loadCustomDomainsAndCerts(ctx)

	return &tunnel.EdgeSnapshot{
		Version:        s.snapshotVersion.Add(1),
		BaseDomain:     sysconfig.DefaultDomain(),
		GatewayRegion:  gwRegion,
		Draining:       draining,
		SecurityConfig: secguard.CurrentConfig(),
		Apps:           edgeApps,
		CustomDomains:  customDomains,
		Certs:          certs,
		Nodes:          nodeInfoMap,
		Bans:           secguard.SnapshotActiveBans(ctx),
	}, nil
}

// FetchStaticAsset 为纯边缘网关提供静态文件本地 LRU 缓存未命中时的一次性安全回源。
// 强制校验 appID 与当前活跃静态站点清单中存在完全匹配的 storageKey，
// 防止边缘节点异常或被篡改时越权读取其他应用代码包、用户云存储或头像文件。
func (s *Service) FetchStaticAsset(appID int64, storageKey string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	key := strings.TrimSpace(storageKey)
	if appID <= 0 || key == "" {
		return nil, gerror.New("静态资源回源参数无效")
	}
	var site *entity.AppStaticSites
	if err := dao.AppStaticSites.Ctx(ctx).Where(do.AppStaticSites{AppId: appID, IsActive: true}).Scan(&site); err != nil || site == nil {
		return nil, gerror.New("目标应用未启用静态托管")
	}
	manifest := staticsite.ParseManifest(site.ManifestJson)
	allowed := false
	for _, ent := range manifest {
		if strings.TrimSpace(ent.StorageKey) == key {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, gerror.New("目标静态文件不在当前应用生效清单中")
	}
	return artifact.DefaultStore().Get(ctx, key)
}

// EnsureDockerNodeHosted 当纯边缘网关首包访问刚重启的 Docker 算力节点时，
// 由 Hub 检查节点托管表并在尚未托管时自动重下发该应用的活跃版本，彻底避免首包 502。
func (s *Service) EnsureDockerNodeHosted(appID int64, nodeUID string) error {
	if s.reconciler == nil || appID <= 0 || strings.TrimSpace(nodeUID) == "" {
		return nil
	}
	if tunnel.DefaultHub().IsAppHostedOnNode(nodeUID, appID) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var appRec *entity.Apps
	if err := dao.Apps.Ctx(ctx).Where(do.Apps{Id: appID}).Scan(&appRec); err != nil || appRec == nil || appRec.ActiveReleaseId <= 0 {
		return nil
	}
	var ws *entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Where(do.Workspaces{Id: appRec.WorkspaceId}).Scan(&ws); err != nil || ws == nil {
		return nil
	}
	_, err := s.reconciler.EnsureAppReady(ctx, ws, appRec, false)
	return err
}

// ResolveNodeRegion 实现 tunnel.NodeRegionResolver，供 Hub 调度器按算力节点地域亲和分配同区边缘网关。
func (s *Service) ResolveNodeRegion(nodeUID string) string {
	uid := strings.TrimSpace(nodeUID)
	if uid == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var n *entity.Nodes
	if err := dao.Nodes.Ctx(ctx).Fields(dao.Nodes.Columns().Region).Where(do.Nodes{NodeUid: uid}).Scan(&n); err != nil || n == nil {
		return ""
	}
	return strings.TrimSpace(n.Region)
}

func loadWorkspaceMap(ctx context.Context) (map[int64]*entity.Workspaces, error) {
	var rows []*entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Scan(&rows); err != nil {
		return nil, gerror.Wrap(err, "构建快照查询工作空间失败")
	}
	out := make(map[int64]*entity.Workspaces, len(rows))
	for _, ws := range rows {
		out[ws.Id] = ws
	}
	return out, nil
}

func loadNodeMaps(ctx context.Context) (map[int64]*entity.Nodes, map[string]tunnel.EdgeNodeInfo, error) {
	var rows []*entity.Nodes
	if err := dao.Nodes.Ctx(ctx).Scan(&rows); err != nil {
		return nil, nil, gerror.Wrap(err, "构建快照查询算力节点失败")
	}
	byID := make(map[int64]*entity.Nodes, len(rows))
	byUID := make(map[string]tunnel.EdgeNodeInfo, len(rows))
	for _, n := range rows {
		byID[n.Id] = n
		byUID[n.NodeUid] = tunnel.EdgeNodeInfo{
			NodeID:           n.Id,
			NodeUID:          n.NodeUid,
			Region:           strings.TrimSpace(n.Region),
			PoolID:           n.PoolId,
			DriverType:       n.DriverType,
			DirectIngressURL: strings.TrimSpace(n.DirectIngressUrl),
			HostIPs:          tunnel.DefaultHub().HostIPs(n.NodeUid),
			AgentTokenHash:   strings.TrimSpace(n.AgentTokenHash),
			Status:           n.Status,
		}
	}
	return byID, byUID, nil
}

func loadActiveStaticMap(ctx context.Context) map[int64]*tunnel.EdgeStaticSite {
	var rows []*entity.AppStaticSites
	_ = dao.AppStaticSites.Ctx(ctx).Where(do.AppStaticSites{IsActive: true}).Scan(&rows)
	out := make(map[int64]*tunnel.EdgeStaticSite, len(rows))
	for _, st := range rows {
		parsed := staticsite.ParseManifest(st.ManifestJson)
		entries := make(map[string]tunnel.EdgeStaticEntry, len(parsed))
		for k, v := range parsed {
			entries[k] = tunnel.EdgeStaticEntry{
				Path:        v.Path,
				ContentType: v.ContentType,
				StorageKey:  v.StorageKey,
			}
		}
		out[st.AppId] = &tunnel.EdgeStaticSite{
			SiteID:      st.Id,
			VersionNo:   st.VersionNo,
			SPAFallback: st.SpaFallback,
			Entries:     entries,
		}
	}
	return out
}

func loadAppDeploymentsMap(ctx context.Context, nodeByID map[int64]*entity.Nodes) map[int64][]tunnel.EdgeAppBackend {
	var rows []*entity.AppDeployments
	_ = dao.AppDeployments.Ctx(ctx).OrderAsc(dao.AppDeployments.Columns().Id).Scan(&rows)
	out := make(map[int64][]tunnel.EdgeAppBackend)
	for _, r := range rows {
		n := nodeByID[r.NodeId]
		if n == nil {
			continue
		}
		// 仅当 Agent 显式通过 FNDECK_AGENT_L4_BIND_IP 将容器四层端口绑定到非回环内网/组网 IP 时才填充 DirectL4Host；
		// 默认绑定 127.0.0.1 时必须留空 DirectL4Host，确保边缘网关直接走并行 yamux / QUIC Datagram 穿透，避免直连黑洞或 3s 超时。
		var (
			l4Ports    map[string]int
			directHost string
		)
		if strings.TrimSpace(r.EndpointsJson) != "" && strings.TrimSpace(r.EndpointsJson) != "[]" {
			var instances []tunnel.ReplicaRuntimeInfo
			if json.Unmarshal([]byte(r.EndpointsJson), &instances) == nil {
				for _, inst := range instances {
					if inst.Running && !inst.Draining && len(inst.L4Ports) > 0 {
						l4Ports = inst.L4Ports
						bindIP := strings.TrimSpace(inst.L4BindIP)
						if bindIP != "" && bindIP != "127.0.0.1" && bindIP != "::1" && bindIP != "localhost" {
							directHost = bindIP
						}
						break
					}
				}
			}
		}
		out[r.AppId] = append(out[r.AppId], tunnel.EdgeAppBackend{
			NodeUID:       n.NodeUid,
			Region:        strings.TrimSpace(n.Region),
			Weight:        r.Weight,
			MaxReplicas:   r.MaxReplicas,
			ReadyReplicas: r.ReadyReplicas,
			ActiveConns:   r.ActiveConns,
			Draining:      r.Draining,
			DirectL4Host:  directHost,
			L4Ports:       l4Ports,
		})
	}
	return out
}

func loadAppPortsMap(ctx context.Context) map[int64][]tunnel.EdgeAppL4Port {
	var rows []*entity.AppPorts
	_ = dao.AppPorts.Ctx(ctx).Where(do.AppPorts{Enabled: true}).OrderAsc(dao.AppPorts.Columns().Id).Scan(&rows)
	out := make(map[int64][]tunnel.EdgeAppL4Port)
	for _, p := range rows {
		out[p.AppId] = append(out[p.AppId], tunnel.EdgeAppL4Port{
			ID:            p.Id,
			Protocol:      strings.ToLower(strings.TrimSpace(p.Protocol)),
			ContainerPort: p.ContainerPort,
			PublicPort:    p.PublicPort,
			Enabled:       p.Enabled,
		})
	}
	return out
}

func buildEdgeAppRoutes(
	ctx context.Context,
	wsMap map[int64]*entity.Workspaces,
	nodeByID map[int64]*entity.Nodes,
	staticByApp map[int64]*tunnel.EdgeStaticSite,
	deploymentsByApp map[int64][]tunnel.EdgeAppBackend,
	portsByApp map[int64][]tunnel.EdgeAppL4Port,
) ([]tunnel.EdgeAppRoute, error) {
	var apps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).Scan(&apps); err != nil {
		return nil, gerror.Wrap(err, "构建快照查询应用列表失败")
	}
	meter := billing.DefaultMeter()
	out := make([]tunnel.EdgeAppRoute, 0, len(apps))
	for _, a := range apps {
		ws := wsMap[a.WorkspaceId]
		if ws == nil {
			continue
		}
		nodeUID := ""
		if n := nodeByID[a.AssignedNodeId]; n != nil {
			nodeUID = n.NodeUid
		}
		cpuCores, memMB, minScale := billing.ParseAppResources(a.ScaleConfigJson)
		var fnBlock, stBlock *tunnel.EdgeBlockReason
		if r := meter.CheckAllowed(ctx, ws.OwnerUserId, a.Id, billing.CheckKindFunction); r != nil {
			fnBlock = &tunnel.EdgeBlockReason{HTTPStatus: r.HTTPStatus, Code: r.Code, Message: r.Message}
		}
		if r := meter.CheckAllowed(ctx, ws.OwnerUserId, a.Id, billing.CheckKindStaticRead); r != nil {
			stBlock = &tunnel.EdgeBlockReason{HTTPStatus: r.HTTPStatus, Code: r.Code, Message: r.Message}
		}
		out = append(out, tunnel.EdgeAppRoute{
			AppID:           a.Id,
			WorkspaceID:     ws.Id,
			OwnerUserID:     ws.OwnerUserId,
			WorkspaceSlug:   ws.Slug,
			AppSlug:         a.Slug,
			PoolID:          a.PoolId,
			AssignedNodeID:  a.AssignedNodeId,
			AssignedNodeUID: nodeUID,
			RoutingStrategy: strings.TrimSpace(a.RoutingStrategy),
			StickyKey:       strings.TrimSpace(a.StickyKey),
			Backends:        deploymentsByApp[a.Id],
			L4Ports:         portsByApp[a.Id],
			ActiveReleaseID: a.ActiveReleaseId,
			AuthMode:        a.AuthMode,
			AccessTokenHash: strings.TrimSpace(a.AccessTokenHash),
			RateLimitQPS:    a.RateLimitQps,
			Status:          a.Status,
			MigratingFrozen: migrationguard.IsAppMigratingStatus(a.Status) && migrationguard.IsAppDataFrozen(ctx, a.Id),
			CPUCores:        cpuCores,
			MemoryMB:        memMB,
			MinScale:        minScale,
			FnBlock:         fnBlock,
			StaticBlock:     stBlock,
			StaticSite:      staticByApp[a.Id],
		})
	}
	return out, nil
}

func loadCustomDomainsAndCerts(ctx context.Context) (map[string]int64, []tunnel.EdgeDomainCert) {
	var rows []*entity.AppDomains
	_ = dao.AppDomains.Ctx(ctx).Where(do.AppDomains{Enabled: true}).Scan(&rows)
	customDomains := make(map[string]int64, len(rows))
	domIDs := make([]int64, 0, len(rows))
	for _, d := range rows {
		h := strings.ToLower(strings.TrimSpace(d.Domain))
		if h != "" && d.AppId > 0 {
			customDomains[h] = d.AppId
			domIDs = append(domIDs, d.Id)
		}
	}
	certMap := domaintls.LoadMap(ctx, domIDs)
	certs := make([]tunnel.EdgeDomainCert, 0, len(certMap))
	for _, d := range rows {
		if cfg, ok := certMap[d.Id]; ok && cfg.EnableHTTPS && cfg.CertPEM != "" && cfg.KeyPEM != "" {
			certs = append(certs, tunnel.EdgeDomainCert{
				Domain:  strings.ToLower(strings.TrimSpace(d.Domain)),
				CertPEM: cfg.CertPEM,
				KeyPEM:  cfg.KeyPEM,
			})
		}
	}
	return customDomains, certs
}
