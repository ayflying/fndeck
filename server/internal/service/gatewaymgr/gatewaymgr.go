// Package gatewaymgr 提供 Hub 中枢对独立边缘入口网关（edge_gateways）的纳管、鉴权、
// 路由快照构建、心跳指标持久化、用量入账及静态资源按需回源能力。
package gatewaymgr

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/domaintls"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	"github.com/ayflying/fndeck/server/internal/service/secguard"
	"github.com/ayflying/fndeck/server/internal/service/staticsite"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// GatewayView 为控制台返回的边缘网关完整运行概览。
type GatewayView struct {
	Id              int64          `json:"id"`
	GatewayUid      string         `json:"gateway_uid"`
	Name            string         `json:"name"`
	Region          string         `json:"region"`
	PublicUrl       string         `json:"public_url"`
	AgentWsUrl      string         `json:"agent_ws_url"`
	PeerUrl         string         `json:"peer_url"`
	Weight          int            `json:"weight"`
	MaxAgents       int            `json:"max_agents"`
	Status          string         `json:"status"`
	Draining        bool           `json:"draining"`
	ConnectedAgents int            `json:"connected_agents"`
	ActiveConns     int            `json:"active_conns"`
	BlockedIpsCount int            `json:"blocked_ips_count"`
	Version         string         `json:"version"`
	Arch            string         `json:"arch"`
	Metrics         map[string]any `json:"metrics,omitempty"`
	LastHeartbeatAt string         `json:"last_heartbeat_at"`
}

// CreateInput 定义注册新边缘网关的参数。
type CreateInput struct {
	Name       string
	Region     string
	PublicUrl  string
	AgentWsUrl string
	PeerUrl    string
	Weight     int
	MaxAgents  int
}

// UpdateInput 定义更新边缘网关配置的参数。
type UpdateInput struct {
	Id         int64
	Name       string
	Region     string
	PublicUrl  string
	AgentWsUrl string
	PeerUrl    string
	Weight     int
	MaxAgents  int
	Draining   *bool
}

// AppReconciler 定义按需触发 Docker 节点重连后应用自愈的薄接口，与中心网关保持一致。
type AppReconciler interface {
	EnsureAppReady(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps, preferFailover bool) (*entity.Nodes, error)
}

// Service 实现边缘网关的持久化管理与 tunnel.GatewaySnapshotProvider 协议回调。
type Service struct {
	gwHub           *tunnel.GatewayHub
	reconciler      AppReconciler
	snapshotVersion atomic.Int64
}

// SetReconciler 注入应用自愈对账服务，确保纯边缘网关首包访问刚重启的 Docker 节点时自动补发活跃版本。
func (s *Service) SetReconciler(r AppReconciler) {
	s.reconciler = r
}

var defaultSvc *Service

// Default 返回全局边缘网关管理服务单例。
func Default() *Service {
	if defaultSvc == nil {
		defaultSvc = &Service{gwHub: tunnel.DefaultGatewayHub()}
	}
	return defaultSvc
}

// New 返回边缘网关管理服务实例。
func New() *Service {
	return Default()
}

// StartPeriodicSync 启动边缘快照低频兜底同步（每 30 秒），确保欠费状态或漏广播事件最终一致。
func (s *Service) StartPeriodicSync(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if len(s.gwHub.OnlineGatewayUIDs()) > 0 {
					s.gwHub.PushSnapshotToAll()
				}
			}
		}
	}()
}

func requireSuperAdmin(ctx context.Context, requireWrite bool) error {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return err
	}
	if !authUser.IsSuperAdmin() {
		return gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可管理边缘网关")
	}
	if requireWrite && !authUser.HasScope(consts.ScopeAdminWrite) {
		return gerror.NewCode(gcode.CodeNotAuthorized, "当前令牌缺少 admin:write 权限")
	}
	return nil
}

// List 返回所有已纳管的边缘网关列表（实时融合内存中枢在线状态）。
func (s *Service) List(ctx context.Context) ([]GatewayView, error) {
	if err := requireSuperAdmin(ctx, false); err != nil {
		return nil, err
	}
	var rows []*entity.EdgeGateways
	if err := dao.EdgeGateways.Ctx(ctx).OrderAsc(dao.EdgeGateways.Columns().Id).Scan(&rows); err != nil {
		return nil, gerror.Wrap(err, "查询边缘网关列表失败")
	}
	onlineSet := make(map[string]struct{})
	for _, uid := range s.gwHub.OnlineGatewayUIDs() {
		onlineSet[uid] = struct{}{}
	}
	out := make([]GatewayView, 0, len(rows))
	for _, row := range rows {
		out = append(out, toGatewayView(row, onlineSet))
	}
	return out, nil
}

// Create 注册一台新的独立边缘网关并一次性返回明文接入令牌（数据库仅保存 SHA-256 哈希）。
func (s *Service) Create(ctx context.Context, in CreateInput) (*GatewayView, string, error) {
	if err := requireSuperAdmin(ctx, true); err != nil {
		return nil, "", err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, "", gerror.NewCode(gcode.CodeValidationFailed, "网关名称不能为空")
	}
	weight := normalizeWeight(in.Weight)
	maxAgents := in.MaxAgents
	if maxAgents < 0 {
		maxAgents = 0
	}

	gwUID, err := crypto.GenerateRandomToken("gw-", 6)
	if err != nil {
		return nil, "", gerror.Wrap(err, "生成网关唯一标识失败")
	}
	plainToken, err := crypto.GenerateRandomToken(consts.GatewayTokenPrefix, 24)
	if err != nil {
		return nil, "", gerror.Wrap(err, "生成网关接入令牌失败")
	}

	id, err := dao.EdgeGateways.Ctx(ctx).Data(do.EdgeGateways{
		GatewayUid: gwUID,
		Name:       name,
		Region:     strings.TrimSpace(in.Region),
		PublicUrl:  strings.TrimRight(strings.TrimSpace(in.PublicUrl), "/"),
		AgentWsUrl: strings.TrimSpace(in.AgentWsUrl),
		PeerUrl:    strings.TrimRight(strings.TrimSpace(in.PeerUrl), "/"),
		TokenHash:  crypto.SHA256Hex(plainToken),
		Weight:     weight,
		MaxAgents:  maxAgents,
		Status:     consts.GatewayStatusOffline,
		Draining:   false,
	}).InsertAndGetId()
	if err != nil {
		return nil, "", gerror.Wrap(err, "创建边缘网关记录失败")
	}

	var rec *entity.EdgeGateways
	_ = dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: id}).Scan(&rec)
	if rec == nil {
		return nil, "", gerror.New("读取新建边缘网关失败")
	}
	view := toGatewayView(rec, nil)
	return &view, plainToken, nil
}

// Update 更新边缘网关的名称、区域、公网/隧道地址、权重、容量上限或排空状态，并即时触发调度更新。
func (s *Service) Update(ctx context.Context, in UpdateInput) (*GatewayView, error) {
	if err := requireSuperAdmin(ctx, true); err != nil {
		return nil, err
	}
	var rec *entity.EdgeGateways
	if err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: in.Id}).Scan(&rec); err != nil || rec == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标边缘网关不存在")
	}
	draining := rec.Draining
	if in.Draining != nil {
		draining = *in.Draining
	}
	weight := normalizeWeight(in.Weight)
	maxAgents := in.MaxAgents
	if maxAgents < 0 {
		maxAgents = 0
	}
	status := rec.Status
	if draining && status == consts.GatewayStatusOnline {
		status = consts.GatewayStatusDraining
	} else if !draining && status == consts.GatewayStatusDraining {
		status = consts.GatewayStatusOnline
	}

	_, err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: rec.Id}).Data(do.EdgeGateways{
		Name:       strings.TrimSpace(in.Name),
		Region:     strings.TrimSpace(in.Region),
		PublicUrl:  strings.TrimRight(strings.TrimSpace(in.PublicUrl), "/"),
		AgentWsUrl: strings.TrimSpace(in.AgentWsUrl),
		PeerUrl:    strings.TrimRight(strings.TrimSpace(in.PeerUrl), "/"),
		Weight:     weight,
		MaxAgents:  maxAgents,
		Draining:   draining,
		Status:     status,
	}).Update()
	if err != nil {
		return nil, gerror.Wrap(err, "更新边缘网关配置失败")
	}

	_ = dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: rec.Id}).Scan(&rec)
	s.gwHub.UpdateGatewayMeta(tunnel.AssignedGateway{
		GatewayUID: rec.GatewayUid,
		Name:       rec.Name,
		Region:     rec.Region,
		AgentWSURL: rec.AgentWsUrl,
		PeerURL:    rec.PeerUrl,
		Weight:     rec.Weight,
	}, rec.Draining)
	if in.Draining != nil {
		s.gwHub.SetGatewayDraining(rec.GatewayUid, draining)
	}

	onlineSet := map[string]struct{}{}
	for _, uid := range s.gwHub.OnlineGatewayUIDs() {
		onlineSet[uid] = struct{}{}
	}
	view := toGatewayView(rec, onlineSet)
	return &view, nil
}

// SetDraining 一键切换边缘网关排空维护状态（通知网关 /health 返回 503 并令 Agent 摘除新隧道）。
func (s *Service) SetDraining(ctx context.Context, id int64, draining bool) (*GatewayView, error) {
	if err := requireSuperAdmin(ctx, true); err != nil {
		return nil, err
	}
	var rec *entity.EdgeGateways
	if err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: id}).Scan(&rec); err != nil || rec == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标边缘网关不存在")
	}
	status := rec.Status
	if draining && status == consts.GatewayStatusOnline {
		status = consts.GatewayStatusDraining
	} else if !draining && status == consts.GatewayStatusDraining {
		status = consts.GatewayStatusOnline
	}
	if _, err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: id}).Data(do.EdgeGateways{
		Draining: draining,
		Status:   status,
	}).Update(); err != nil {
		return nil, gerror.Wrap(err, "切换边缘网关排空状态失败")
	}
	s.gwHub.SetGatewayDraining(rec.GatewayUid, draining)
	_ = dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: id}).Scan(&rec)
	onlineSet := map[string]struct{}{}
	for _, uid := range s.gwHub.OnlineGatewayUIDs() {
		onlineSet[uid] = struct{}{}
	}
	view := toGatewayView(rec, onlineSet)
	return &view, nil
}

// RegenerateToken 重置边缘网关接入令牌并断开旧会话。
func (s *Service) RegenerateToken(ctx context.Context, id int64) (string, string, error) {
	if err := requireSuperAdmin(ctx, true); err != nil {
		return "", "", err
	}
	var rec *entity.EdgeGateways
	if err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: id}).Scan(&rec); err != nil || rec == nil {
		return "", "", gerror.NewCode(gcode.CodeNotFound, "目标边缘网关不存在")
	}
	plainToken, err := crypto.GenerateRandomToken(consts.GatewayTokenPrefix, 24)
	if err != nil {
		return "", "", gerror.Wrap(err, "生成新网关令牌失败")
	}
	if _, err = dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: id}).Data(do.EdgeGateways{
		TokenHash: crypto.SHA256Hex(plainToken),
	}).Update(); err != nil {
		return "", "", gerror.Wrap(err, "更新网关令牌哈希失败")
	}
	s.gwHub.DisconnectGateway(rec.GatewayUid)
	return rec.GatewayUid, plainToken, nil
}

// Delete 软删除边缘网关并断开其活跃会话。
func (s *Service) Delete(ctx context.Context, id int64) error {
	if err := requireSuperAdmin(ctx, true); err != nil {
		return err
	}
	var rec *entity.EdgeGateways
	if err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: id}).Scan(&rec); err != nil || rec == nil {
		return gerror.NewCode(gcode.CodeNotFound, "目标边缘网关不存在")
	}
	if _, err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: id}).Delete(); err != nil {
		return gerror.Wrap(err, "删除边缘网关失败")
	}
	s.gwHub.DisconnectGateway(rec.GatewayUid)
	return nil
}

// ---------- 以下实现 tunnel.GatewaySnapshotProvider ----------

// VerifyGatewayCredentials 校验接入 Hub 的边缘网关 UID 与令牌哈希，并将状态标记为在线/排空中。
func (s *Service) VerifyGatewayCredentials(rawCtx any, gatewayUID, token string) (*tunnel.AssignedGateway, bool, error) {
	ctx, ok := rawCtx.(context.Context)
	if !ok || ctx == nil {
		ctx = context.Background()
	}
	var rec *entity.EdgeGateways
	if err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{GatewayUid: strings.TrimSpace(gatewayUID)}).Scan(&rec); err != nil || rec == nil {
		return nil, false, gerror.NewCode(gcode.CodeNotAuthorized, "未知边缘网关标识")
	}
	if rec.Status == consts.GatewayStatusDisabled {
		return nil, false, gerror.NewCode(gcode.CodeNotAuthorized, "该边缘网关已被禁用")
	}
	if crypto.SHA256Hex(strings.TrimSpace(token)) != strings.TrimSpace(rec.TokenHash) {
		return nil, false, gerror.NewCode(gcode.CodeNotAuthorized, "边缘网关认证令牌无效")
	}
	nextStatus := consts.GatewayStatusOnline
	if rec.Draining {
		nextStatus = consts.GatewayStatusDraining
	}
	_, _ = dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: rec.Id}).Data(do.EdgeGateways{
		Status:          nextStatus,
		LastHeartbeatAt: gtime.Now(),
	}).Update()
	return &tunnel.AssignedGateway{
		GatewayUID: rec.GatewayUid,
		Name:       rec.Name,
		Region:     rec.Region,
		AgentWSURL: rec.AgentWsUrl,
		PeerURL:    rec.PeerUrl,
		Weight:     rec.Weight,
	}, rec.Draining, nil
}

// OnGatewayHeartbeat 持久化边缘网关实时心跳统计（连接数、封禁数、日志队列水位与宿主机指标）。
func (s *Service) OnGatewayHeartbeat(gatewayUID string, hb tunnel.GatewayHeartbeatPayload) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var rec *entity.EdgeGateways
	if err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{GatewayUid: gatewayUID}).Scan(&rec); err != nil || rec == nil {
		return
	}
	metrics := hb.Metrics
	if metrics == nil {
		metrics = map[string]any{}
	}
	metrics["pending_logs"] = hb.PendingLogs
	metrics["dropped_logs"] = hb.DroppedLogs
	metrics["node_uids"] = hb.NodeUIDs
	rawMetrics, _ := json.Marshal(metrics)

	nextStatus := consts.GatewayStatusOnline
	if rec.Draining || hb.Draining {
		nextStatus = consts.GatewayStatusDraining
	}
	_, _ = dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: rec.Id}).Data(do.EdgeGateways{
		Status:          nextStatus,
		ConnectedAgents: hb.ConnectedAgents,
		ActiveConns:     hb.ActiveConns,
		BlockedIpsCount: hb.BlockedIPsCount,
		Version:         strings.TrimSpace(hb.Version),
		Arch:            strings.TrimSpace(hb.Arch),
		MetricsJson:     string(rawMetrics),
		LastHeartbeatAt: gtime.Now(),
	}).Update()
}

// OnGatewayDisconnect 边缘网关断开时回写数据库为 offline。
func (s *Service) OnGatewayDisconnect(gatewayUID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{GatewayUid: gatewayUID}).Data(do.EdgeGateways{
		Status:          consts.GatewayStatusOffline,
		ConnectedAgents: 0,
		ActiveConns:     0,
	}).Update()
}

// ListAssignableGateways 返回数据库中处于在线且未排空的可分配边缘网关列表。
func (s *Service) ListAssignableGateways() []tunnel.AssignedGateway {
	return s.gwHub.ComputeAssignedGateways()
}

// BuildEdgeSnapshot 为目标边缘网关构建完整的纯内存路由、节点鉴权哈希、静态索引、SNI 证书与安全策略快照。
func (s *Service) BuildEdgeSnapshot(gatewayUID string) (*tunnel.EdgeSnapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var gwRec *entity.EdgeGateways
	_ = dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{GatewayUid: gatewayUID}).Scan(&gwRec)
	draining := gwRec != nil && gwRec.Draining

	var workspaces []*entity.Workspaces
	if err := dao.Workspaces.Ctx(ctx).Scan(&workspaces); err != nil {
		return nil, gerror.Wrap(err, "构建快照查询工作空间失败")
	}
	wsMap := make(map[int64]*entity.Workspaces, len(workspaces))
	for _, ws := range workspaces {
		wsMap[ws.Id] = ws
	}

	var nodes []*entity.Nodes
	if err := dao.Nodes.Ctx(ctx).Scan(&nodes); err != nil {
		return nil, gerror.Wrap(err, "构建快照查询算力节点失败")
	}
	nodeByID := make(map[int64]*entity.Nodes, len(nodes))
	nodeInfoMap := make(map[string]tunnel.EdgeNodeInfo, len(nodes))
	for _, n := range nodes {
		nodeByID[n.Id] = n
		nodeInfoMap[n.NodeUid] = tunnel.EdgeNodeInfo{
			NodeID:           n.Id,
			NodeUID:          n.NodeUid,
			PoolID:           n.PoolId,
			DriverType:       n.DriverType,
			DirectIngressURL: strings.TrimSpace(n.DirectIngressUrl),
			AgentTokenHash:   strings.TrimSpace(n.AgentTokenHash),
			Status:           n.Status,
		}
	}

	var staticRows []*entity.AppStaticSites
	_ = dao.AppStaticSites.Ctx(ctx).Where(do.AppStaticSites{IsActive: true}).Scan(&staticRows)
	staticByApp := make(map[int64]*tunnel.EdgeStaticSite, len(staticRows))
	for _, st := range staticRows {
		parsed := staticsite.ParseManifest(st.ManifestJson)
		entries := make(map[string]tunnel.EdgeStaticEntry, len(parsed))
		for k, v := range parsed {
			entries[k] = tunnel.EdgeStaticEntry{
				Path:        v.Path,
				ContentType: v.ContentType,
				StorageKey:  v.StorageKey,
			}
		}
		staticByApp[st.AppId] = &tunnel.EdgeStaticSite{
			SiteID:      st.Id,
			VersionNo:   st.VersionNo,
			SPAFallback: st.SpaFallback,
			Entries:     entries,
		}
	}

	var apps []*entity.Apps
	if err := dao.Apps.Ctx(ctx).Scan(&apps); err != nil {
		return nil, gerror.Wrap(err, "构建快照查询应用列表失败")
	}

	meter := billing.DefaultMeter()
	edgeApps := make([]tunnel.EdgeAppRoute, 0, len(apps))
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
		edgeApps = append(edgeApps, tunnel.EdgeAppRoute{
			AppID:           a.Id,
			WorkspaceID:     ws.Id,
			OwnerUserID:     ws.OwnerUserId,
			WorkspaceSlug:   ws.Slug,
			AppSlug:         a.Slug,
			PoolID:          a.PoolId,
			AssignedNodeID:  a.AssignedNodeId,
			AssignedNodeUID: nodeUID,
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

	var domRows []*entity.AppDomains
	_ = dao.AppDomains.Ctx(ctx).Where(do.AppDomains{Enabled: true}).Scan(&domRows)
	customDomains := make(map[string]int64, len(domRows))
	domIDs := make([]int64, 0, len(domRows))
	for _, d := range domRows {
		h := strings.ToLower(strings.TrimSpace(d.Domain))
		if h != "" && d.AppId > 0 {
			customDomains[h] = d.AppId
			domIDs = append(domIDs, d.Id)
		}
	}
	certMap := domaintls.LoadMap(ctx, domIDs)
	certs := make([]tunnel.EdgeDomainCert, 0, len(certMap))
	for _, d := range domRows {
		if cfg, ok := certMap[d.Id]; ok && cfg.EnableHTTPS && cfg.CertPEM != "" && cfg.KeyPEM != "" {
			certs = append(certs, tunnel.EdgeDomainCert{
				Domain:  strings.ToLower(strings.TrimSpace(d.Domain)),
				CertPEM: cfg.CertPEM,
				KeyPEM:  cfg.KeyPEM,
			})
		}
	}

	ver := s.snapshotVersion.Add(1)
	return &tunnel.EdgeSnapshot{
		Version:        ver,
		BaseDomain:     sysconfig.DefaultDomain(),
		Draining:       draining,
		SecurityConfig: secguard.CurrentConfig(),
		Apps:           edgeApps,
		CustomDomains:  customDomains,
		Certs:          certs,
		Nodes:          nodeInfoMap,
		Bans:           secguard.SnapshotActiveBans(ctx),
	}, nil
}

// OnEdgeUsageReport 将边缘网关低频预聚合上报的计费增量精确写入中心计费计量引擎。
func (s *Service) OnEdgeUsageReport(_ string, payload tunnel.GatewayReportUsagePayload) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	meter := billing.DefaultMeter()
	for _, u := range payload.Usage {
		if u.AppID <= 0 || u.OwnerUserID <= 0 {
			continue
		}
		meta := &billing.AppOwnerMeta{
			AppID:       u.AppID,
			WorkspaceID: u.WorkspaceID,
			OwnerUserID: u.OwnerUserID,
			PoolID:      u.PoolID,
		}
		if u.FnInvocations > 0 || u.FnEgressBytes > 0 || u.FnGBs > 0 || u.FnVCPUSec > 0 {
			meter.RecordFunctionComputeUsage(ctx, meta, u.FnInvocations, u.FnVCPUSec, 0, u.FnGBs, 0, u.FnEgressBytes)
		}
		if u.StaticRequests > 0 || u.StaticEgress > 0 {
			meter.RecordStaticUsage(ctx, meta, u.StaticRequests, u.StaticEgress)
		}
	}
}

// FetchStaticAsset 为纯边缘网关提供静态文件缓存未命中时的一次性安全回源。
func (s *Service) FetchStaticAsset(_ int64, storageKey string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	key := strings.TrimSpace(storageKey)
	if key == "" {
		return nil, gerror.New("静态资源存储键不能为空")
	}
	return artifact.DefaultStore().Get(ctx, key)
}

// EnsureDockerNodeHosted 当纯边缘网关首包访问刚重启的 Docker 算力节点时，由 Hub 触发该应用活跃版本自动重下发自愈。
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

func normalizeWeight(w int) int {
	if w <= 0 {
		return 100
	}
	if w > 1000 {
		return 1000
	}
	return w
}

func toGatewayView(row *entity.EdgeGateways, onlineSet map[string]struct{}) GatewayView {
	status := row.Status
	if onlineSet != nil {
		if _, online := onlineSet[row.GatewayUid]; online {
			if row.Draining {
				status = consts.GatewayStatusDraining
			} else {
				status = consts.GatewayStatusOnline
			}
		} else if status != consts.GatewayStatusDisabled {
			status = consts.GatewayStatusOffline
		}
	}
	var metrics map[string]any
	if strings.TrimSpace(row.MetricsJson) != "" && strings.TrimSpace(row.MetricsJson) != "{}" {
		_ = json.Unmarshal([]byte(row.MetricsJson), &metrics)
	}
	hbAt := ""
	if row.LastHeartbeatAt != nil {
		hbAt = row.LastHeartbeatAt.Format("Y-m-d H:i:s")
	}
	return GatewayView{
		Id:              row.Id,
		GatewayUid:      row.GatewayUid,
		Name:            row.Name,
		Region:          row.Region,
		PublicUrl:       row.PublicUrl,
		AgentWsUrl:      row.AgentWsUrl,
		PeerUrl:         row.PeerUrl,
		Weight:          row.Weight,
		MaxAgents:       row.MaxAgents,
		Status:          status,
		Draining:        row.Draining,
		ConnectedAgents: row.ConnectedAgents,
		ActiveConns:     row.ActiveConns,
		BlockedIpsCount: row.BlockedIpsCount,
		Version:         row.Version,
		Arch:            row.Arch,
		Metrics:         metrics,
		LastHeartbeatAt: hbAt,
	}
}
