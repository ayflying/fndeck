// Package gatewaymgr 提供 Hub 中枢对独立边缘入口网关（edge_gateways）的持久化纳管能力。
// 按职责拆分为三个文件：
// - gatewaymgr.go：超管 CRUD、令牌签发/重置、排空维护与定时兜底同步；
// - snapshot.go：边缘全内存路由/证书/静态快照构建、静态按需回源与 Docker 重启自愈；
// - telemetry_ingest.go：网关握手鉴权、心跳落库、离线处理与边缘预聚合用量入账。
package gatewaymgr

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/selfupdate"
	"github.com/ayflying/fndeck/server/internal/service/autoupdate"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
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
	Version           string         `json:"version"`
	BuildCommit       string         `json:"build_commit"`
	RunningImage      string         `json:"running_image"`
	SelfUpdateCapable bool           `json:"self_update_capable"`
	SelfUpdateMethod  string         `json:"self_update_method"`
	SelfUpdateHint    string         `json:"self_update_hint"`
	UpdateAvailable   bool           `json:"update_available"`
	UpdateStatus      string         `json:"update_status"`
	UpdateMessage     string         `json:"update_message"`
	Arch              string         `json:"arch"`
	Metrics           map[string]any `json:"metrics,omitempty"`
	LastHeartbeatAt   string         `json:"last_heartbeat_at"`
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

// AppReconciler 定义按需触发 Docker 节点重连后应用自愈的薄接口，避免与 service/app 循环依赖。
type AppReconciler interface {
	EnsureAppReady(ctx context.Context, ws *entity.Workspaces, appRec *entity.Apps, preferFailover bool) (*entity.Nodes, error)
}

// Service 实现边缘网关的持久化管理与 tunnel.GatewaySnapshotProvider 协议回调。
type Service struct {
	gwHub           *tunnel.GatewayHub
	reconciler      AppReconciler
	snapshotVersion atomic.Int64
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

// SetReconciler 注入应用自愈对账服务，确保纯边缘网关首包访问刚重启的 Docker 节点时自动补发活跃版本。
func (s *Service) SetReconciler(r AppReconciler) {
	s.reconciler = r
}

// StartPeriodicSync 启动边缘快照低频兜底同步（每 120 秒巡检一次；配合内容哈希判重，无变更时 0 字节发送），
// 确保欠费状态变更或极端漏广播事件最终一致且不产生无效周期流量。
func (s *Service) StartPeriodicSync(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(120 * time.Second)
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
	onlineSet := s.onlineSet()
	out := make([]GatewayView, 0, len(rows))
	for _, row := range rows {
		out = append(out, s.toGatewayView(row, onlineSet))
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
		Weight:     normalizeWeight(in.Weight),
		MaxAgents:  maxZero(in.MaxAgents),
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
	view := s.toGatewayView(rec, nil)
	return &view, plainToken, nil
}

// Update 更新边缘网关的配置并即时同步调度中枢与在线 Agent。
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
	status := resolveDrainingStatus(rec.Status, draining)

	_, err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: rec.Id}).Data(do.EdgeGateways{
		Name:       strings.TrimSpace(in.Name),
		Region:     strings.TrimSpace(in.Region),
		PublicUrl:  strings.TrimRight(strings.TrimSpace(in.PublicUrl), "/"),
		AgentWsUrl: strings.TrimSpace(in.AgentWsUrl),
		PeerUrl:    strings.TrimRight(strings.TrimSpace(in.PeerUrl), "/"),
		Weight:     normalizeWeight(in.Weight),
		MaxAgents:  maxZero(in.MaxAgents),
		Draining:   draining,
		Status:     status,
	}).Update()
	if err != nil {
		return nil, gerror.Wrap(err, "更新边缘网关配置失败")
	}

	_ = dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: rec.Id}).Scan(&rec)
	s.gwHub.UpdateGatewayMeta(toAssignedGateway(rec), rec.Draining)
	if in.Draining != nil {
		s.gwHub.SetGatewayDraining(rec.GatewayUid, draining)
	}
	view := s.toGatewayView(rec, s.onlineSet())
	return &view, nil
}

// SetDraining 一键切换边缘网关排空维护状态（通知网关 /health 返回 503 并令 Agent 摘除新隧道）。
func (s *Service) SetDraining(ctx context.Context, id int64, draining bool) (*GatewayView, error) {
	if err := requireSuperAdmin(ctx, true); err != nil {
		return nil, err
	}
	rec, err := s.SetDrainingInternal(ctx, id, draining, "manual")
	if err != nil {
		return nil, err
	}
	view := s.toGatewayView(rec, s.onlineSet())
	return &view, nil
}

// SetDrainingInternal 供超管接口与后台自动更新引擎复用的边缘网关排空状态切换实现。
func (s *Service) SetDrainingInternal(ctx context.Context, id int64, draining bool, reason string) (*entity.EdgeGateways, error) {
	var rec *entity.EdgeGateways
	if err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: id}).Scan(&rec); err != nil || rec == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标边缘网关不存在")
	}
	if _, err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: id}).Data(do.EdgeGateways{
		Draining: draining,
		Status:   resolveDrainingStatus(rec.Status, draining),
	}).Update(); err != nil {
		return nil, gerror.Wrap(err, "切换边缘网关排空状态失败")
	}
	s.gwHub.SetGatewayDraining(rec.GatewayUid, draining)
	_ = dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: id}).Scan(&rec)
	_ = reason
	return rec, nil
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

func (s *Service) onlineSet() map[string]struct{} {
	set := make(map[string]struct{})
	for _, uid := range s.gwHub.OnlineGatewayUIDs() {
		set[uid] = struct{}{}
	}
	return set
}

func toAssignedGateway(rec *entity.EdgeGateways) tunnel.AssignedGateway {
	return tunnel.AssignedGateway{
		GatewayUID: rec.GatewayUid,
		Name:       rec.Name,
		Region:     rec.Region,
		AgentWSURL: rec.AgentWsUrl,
		PeerURL:    rec.PeerUrl,
		Weight:     rec.Weight,
		MaxAgents:  rec.MaxAgents,
	}
}

func resolveDrainingStatus(curStatus string, draining bool) string {
	if draining && curStatus == consts.GatewayStatusOnline {
		return consts.GatewayStatusDraining
	}
	if !draining && curStatus == consts.GatewayStatusDraining {
		return consts.GatewayStatusOnline
	}
	return curStatus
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

func maxZero(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

func (s *Service) toGatewayView(row *entity.EdgeGateways, onlineSet map[string]struct{}) GatewayView {
	status := row.Status
	if onlineSet != nil {
		_, online := onlineSet[row.GatewayUid]
		if !online && s != nil && s.gwHub != nil {
			online = s.gwHub.IsOnline(row.GatewayUid)
		}
		if online {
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
	// 实时融合内存中枢的最终生效地址与来源，确保刚上线或刚清空手动覆盖后控制台立刻回显准确地址。
	if s != nil && s.gwHub != nil {
		if effWS, effSrc, effPeer, repPub, hostIPs, ok := s.gwHub.EffectiveEndpoint(row.GatewayUid); ok {
			if metrics == nil {
				metrics = map[string]any{}
			}
			if effWS != "" {
				metrics["effective_agent_ws_url"] = effWS
			} else {
				delete(metrics, "effective_agent_ws_url")
			}
			if effSrc != "" {
				metrics["agent_ws_source"] = effSrc
			} else {
				delete(metrics, "agent_ws_source")
			}
			if effPeer != "" {
				metrics["effective_peer_url"] = effPeer
			}
			if repPub != "" {
				metrics["reported_public_url"] = repPub
			}
			if len(hostIPs) > 0 {
				metrics["host_ips"] = hostIPs
			}
		}
	}
	hbAt := ""
	if row.LastHeartbeatAt != nil {
		hbAt = row.LastHeartbeatAt.Format("Y-m-d H:i:s")
	}

	persisted := autoupdate.ParseMetaFromMap(metrics)
	version := strings.TrimSpace(row.Version)
	buildCommit := persisted.BuildCommit
	runningImage := persisted.RunningImage
	selfCapable := persisted.SelfUpdateCapable
	selfMethod := persisted.SelfUpdateMethod
	selfHint := persisted.SelfUpdateHint

	if s != nil && s.gwHub != nil {
		if rtMeta, ok := s.gwHub.GatewayMeta(row.GatewayUid); ok {
			if rtMeta.Version != "" {
				version = rtMeta.Version
			}
			if rtMeta.BuildCommit != "" {
				buildCommit = rtMeta.BuildCommit
			}
			if rtMeta.RunningImage != "" {
				runningImage = rtMeta.RunningImage
			}
			if rtMeta.SelfUpdateMethod != "" || rtMeta.SelfUpdateCapable || rtMeta.SelfUpdateHint != "" {
				selfCapable = rtMeta.SelfUpdateCapable
				selfMethod = rtMeta.SelfUpdateMethod
				selfHint = rtMeta.SelfUpdateHint
			}
		}
	}
	isLive := status == consts.GatewayStatusOnline || status == consts.GatewayStatusDraining
	if isLive && !selfCapable && selfHint == "" {
		selfHint = "旧版网关或未挂载 /var/run/docker.sock，请在容器编排中挂载 docker.sock 并升级一次最新镜像后即可开启自动更新"
	}
	updateAvailable := false
	if isLive {
		updateAvailable = selfupdate.NeedsUpdate(version, buildCommit, consts.CurrentVersion(), consts.CurrentBuildCommit())
	}
	st := autoupdate.SnapshotGatewayStatus(row.GatewayUid, version, buildCommit)

	return GatewayView{
		Id:                row.Id,
		GatewayUid:        row.GatewayUid,
		Name:              row.Name,
		Region:            row.Region,
		PublicUrl:         row.PublicUrl,
		AgentWsUrl:        row.AgentWsUrl,
		PeerUrl:           row.PeerUrl,
		Weight:            row.Weight,
		MaxAgents:         row.MaxAgents,
		Status:            status,
		Draining:          row.Draining,
		ConnectedAgents:   row.ConnectedAgents,
		ActiveConns:       row.ActiveConns,
		BlockedIpsCount:   row.BlockedIpsCount,
		Version:           version,
		BuildCommit:       buildCommit,
		RunningImage:      runningImage,
		SelfUpdateCapable: selfCapable,
		SelfUpdateMethod:  selfMethod,
		SelfUpdateHint:    selfHint,
		UpdateAvailable:   updateAvailable,
		UpdateStatus:      st.Status,
		UpdateMessage:     st.Message,
		Arch:              row.Arch,
		Metrics:           metrics,
		LastHeartbeatAt:   hbAt,
	}
}
