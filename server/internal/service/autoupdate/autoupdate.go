// Package autoupdate 负责算力节点（fndeck-agent）与边缘网关（fndeck-gateway）的版本对账、
// 单台一键在线更新、批量金丝雀顺序滚动更新与后台定时自动更新巡检。
// 安全机制：
//  1. 先排空再重启：多节点计算池内升级 Agent 前自动标记排空并将本节点应用零停机驱逐至同池其他在线节点，新版本重连确认健康后自动解除排空；
//  2. 严格顺序金丝雀：每次仅升级 1 台，等待其以新版本重新上线确认健康后再升下一台；
//  3. 失败即熔断：排空驱逐失败、拉取失败、容器启动回滚或超时未恢复时立即回滚排空标记并暂停后续批次，防止业务中断或全网雪崩；
//  4. 冷却退避：已是最新镜像或失败/不支持的目标自动进入冷却期，避免死循环拉取；
//  5. 多 Hub 副本防重：后台自动巡检通过 Redis 分布式锁防重复触发。
package autoupdate

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/selfupdate"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	defaultCheckIntervalMin        = 10
	defaultCanaryWaitSec           = 90
	defaultLongConnDrainTimeoutSec = 60
	defaultGatewayPreDrainSec      = 10
	startupGraceDelay              = 45 * time.Second
	connectTriggerDebounce         = 15 * time.Second
	statusDisplayTTL               = 20 * time.Minute
	upToDateCooldown               = 10 * time.Minute
	failureCooldown                = 30 * time.Minute
	distributedLockKey             = "fnd:autoupdate:scan_lock"
)

// Config 描述算力节点与边缘网关的自动更新热配置。
type Config struct {
	AutoUpdateAgent            bool   `json:"auto_update_agent"`
	AutoUpdateGateway          bool   `json:"auto_update_gateway"`
	CheckIntervalMin           int    `json:"check_interval_min"`
	CanaryWaitSec              int    `json:"canary_wait_sec"`
	LongConnDrainTimeoutSec    int    `json:"long_conn_drain_timeout_sec"`
	GatewayPreDrainSec         int    `json:"gateway_pre_drain_sec"`
	MaintenanceWindow          string `json:"maintenance_window"`
	DeferSingleReplicaWhenBusy bool   `json:"defer_single_replica_when_busy"`
	AgentImageOverride         string `json:"agent_image_override"`
	GatewayImageOverride       string `json:"gateway_image_override"`
}

// TargetStatus 记录单台算力节点或边缘网关最近一次自更新的状态快照。
type TargetStatus struct {
	Status        string    `json:"status"` // updating / succeeded / up_to_date / failed / unsupported
	Message       string    `json:"message"`
	TargetImage   string    `json:"target_image,omitempty"`
	UpdatedAt     string    `json:"updated_at,omitempty"`
	at            time.Time
	cooldownUntil time.Time
}

// TriggerResponse 描述单台节点或网关触发自更新的即时结果。
type TriggerResponse struct {
	Status      string
	Method      string
	Message     string
	TargetImage string
}

// RolloutResponse 描述批量金丝雀滚动更新启动结果。
type RolloutResponse struct {
	Started bool
	Total   int
	UIDs    []string
	Skipped int
	Message string
}

// NodeUpgradeHooks 描述算力节点在线/自动更新前的自动排空驱逐与更新后恢复调度钩子。
// 通过启动装配阶段注入，避免 autoupdate 与 node/app 服务层产生循环依赖。
type NodeUpgradeHooks struct {
	PrepareNode func(ctx context.Context, nodeID int64, nodeUID, nodeName, reason string, cfg Config) (autoDrained bool, deferred bool, summary string, err error)
	RestoreNode func(ctx context.Context, nodeID int64, nodeUID, nodeName, reason string) error
}

var (
	cfgMu      sync.RWMutex
	currentCfg = DefaultConfig()

	stateMu       sync.RWMutex
	nodeStates    = make(map[string]TargetStatus)
	gatewayStates = make(map[string]TargetStatus)

	upgradeHooksMu      sync.RWMutex
	nodeUpgradeHooks    NodeUpgradeHooks
	gatewayUpgradeHooks GatewayUpgradeHooks

	// 供单元测试注入替换的底层通信与恢复等待函数（生产环境指向真实隧道与轮询实现）
	callNodeSelfUpdateFn = func(ctx context.Context, nodeUID string, req tunnel.SelfUpdateRequest) (*tunnel.SelfUpdateResult, error) {
		return tunnel.DefaultHub().CallSelfUpdate(ctx, nodeUID, req)
	}
	watchNodeRecoveryFn = watchNodeRecovery

	callGatewaySelfUpdateFn = func(ctx context.Context, gatewayUID string, req tunnel.SelfUpdateRequest) (*tunnel.SelfUpdateResult, error) {
		return tunnel.DefaultGatewayHub().CallGatewaySelfUpdate(ctx, gatewayUID, req)
	}
	watchGatewayRecoveryFn = watchGatewayRecovery

	postRestoreSettle = 3 * time.Second

	connectDebounceMu    sync.Mutex
	connectDebounceTimer *time.Timer
	connectDebounceDur   = connectTriggerDebounce

	pipelineRolloutRunning atomic.Bool
	agentRolloutRunning    atomic.Bool
	gatewayRolloutRunning  atomic.Bool
	startOnce              sync.Once
)

// RegisterNodeUpgradeHooks 注册算力节点自更新前后的自动排空/驱逐与恢复调度回调。
func RegisterNodeUpgradeHooks(hooks NodeUpgradeHooks) {
	upgradeHooksMu.Lock()
	nodeUpgradeHooks = hooks
	upgradeHooksMu.Unlock()
}

// RegisterGatewayUpgradeHooks 注册边缘网关自更新前后的自动排空（LB 摘流 + 长连接等待）与恢复回调。
func RegisterGatewayUpgradeHooks(hooks GatewayUpgradeHooks) {
	upgradeHooksMu.Lock()
	gatewayUpgradeHooks = hooks
	upgradeHooksMu.Unlock()
}

func getNodeUpgradeHooks() NodeUpgradeHooks {
	upgradeHooksMu.RLock()
	h := nodeUpgradeHooks
	upgradeHooksMu.RUnlock()
	return h
}

func getGatewayUpgradeHooks() GatewayUpgradeHooks {
	upgradeHooksMu.RLock()
	h := gatewayUpgradeHooks
	upgradeHooksMu.RUnlock()
	return h
}

func restoreGatewayAfterUpgrade(ctx context.Context, gatewayID int64, gatewayUID, gatewayName, reason string) {
	hooks := getGatewayUpgradeHooks()
	if hooks.RestoreGateway == nil || gatewayID <= 0 {
		return
	}
	if err := hooks.RestoreGateway(ctx, gatewayID, gatewayUID, gatewayName, reason); err != nil {
		g.Log().Warningf(ctx, "边缘网关 %s (%s) 更新后自动恢复服务失败(reason=%s): %v", gatewayName, gatewayUID, reason, err)
	} else {
		g.Log().Infof(ctx, "边缘网关 %s (%s) 已自动解除排空并恢复接流(reason=%s)", gatewayName, gatewayUID, reason)
	}
}

func restoreNodeAfterUpgrade(ctx context.Context, nodeID int64, nodeUID, nodeName, reason string) {
	hooks := getNodeUpgradeHooks()
	if hooks.RestoreNode == nil || nodeID <= 0 {
		return
	}
	if err := hooks.RestoreNode(ctx, nodeID, nodeUID, nodeName, reason); err != nil {
		g.Log().Warningf(ctx, "算力节点 %s (%s) 更新后自动恢复调度失败(reason=%s): %v", nodeName, nodeUID, reason, err)
	} else {
		g.Log().Infof(ctx, "算力节点 %s (%s) 已自动解除排空并恢复调度(reason=%s)", nodeName, nodeUID, reason)
	}
}

func restoreReason(base string, recovered bool) string {
	if recovered {
		return base + "_recovered"
	}
	return base + "_timeout_rollback"
}

// DefaultConfig 返回开箱即用的默认自动更新策略（算力节点与边缘网关均默认开启安全金丝雀自动更新、60 秒长连接排空与单副本保护）。
func DefaultConfig() Config {
	return Config{
		AutoUpdateAgent:            true,
		AutoUpdateGateway:          true,
		CheckIntervalMin:           defaultCheckIntervalMin,
		CanaryWaitSec:              defaultCanaryWaitSec,
		LongConnDrainTimeoutSec:    defaultLongConnDrainTimeoutSec,
		GatewayPreDrainSec:         defaultGatewayPreDrainSec,
		MaintenanceWindow:          "",
		DeferSingleReplicaWhenBusy: true,
	}
}

// NormalizeConfig 规整并约束自动更新策略边界值。
func NormalizeConfig(cfg Config) Config {
	if cfg.CheckIntervalMin <= 0 {
		cfg.CheckIntervalMin = defaultCheckIntervalMin
	}
	if cfg.CheckIntervalMin < 2 {
		cfg.CheckIntervalMin = 2
	}
	if cfg.CheckIntervalMin > 1440 {
		cfg.CheckIntervalMin = 1440
	}
	if cfg.CanaryWaitSec <= 0 {
		cfg.CanaryWaitSec = defaultCanaryWaitSec
	}
	if cfg.CanaryWaitSec < 20 {
		cfg.CanaryWaitSec = 20
	}
	if cfg.CanaryWaitSec > 300 {
		cfg.CanaryWaitSec = 300
	}
	if cfg.LongConnDrainTimeoutSec < 0 {
		cfg.LongConnDrainTimeoutSec = defaultLongConnDrainTimeoutSec
	}
	if cfg.LongConnDrainTimeoutSec > 300 {
		cfg.LongConnDrainTimeoutSec = 300
	}
	if cfg.GatewayPreDrainSec <= 0 {
		cfg.GatewayPreDrainSec = defaultGatewayPreDrainSec
	}
	if cfg.GatewayPreDrainSec < 2 {
		cfg.GatewayPreDrainSec = 2
	}
	if cfg.GatewayPreDrainSec > 60 {
		cfg.GatewayPreDrainSec = 60
	}
	cfg.MaintenanceWindow = NormalizeMaintenanceWindow(cfg.MaintenanceWindow)
	cfg.AgentImageOverride = strings.TrimSpace(cfg.AgentImageOverride)
	cfg.GatewayImageOverride = strings.TrimSpace(cfg.GatewayImageOverride)
	return cfg
}

// CurrentConfig 返回当前生效的自动更新策略快照。
func CurrentConfig() Config {
	cfgMu.RLock()
	c := currentCfg
	cfgMu.RUnlock()
	return c
}

// ApplyConfig 热更新内存中的自动更新策略。
func ApplyConfig(cfg Config) {
	norm := NormalizeConfig(cfg)
	cfgMu.Lock()
	currentCfg = norm
	cfgMu.Unlock()
}

// SnapshotRolloutRunning 返回当前 Agent 与边缘网关批量滚动更新任务的运行态标志。
func SnapshotRolloutRunning() (agentRunning, gatewayRunning bool) {
	return agentRolloutRunning.Load(), gatewayRolloutRunning.Load()
}

// SnapshotNodeStatus 返回指定算力节点当前的自更新状态（若已自动完成重连更新则自动收敛为 succeeded）。
func SnapshotNodeStatus(nodeUID, currentVer, currentCommit string) TargetStatus {
	stateMu.RLock()
	st, ok := nodeStates[strings.TrimSpace(nodeUID)]
	stateMu.RUnlock()
	if !ok {
		return TargetStatus{}
	}
	if st.Status == selfupdate.StatusUpdating && currentVer != "" &&
		!selfupdate.NeedsUpdate(currentVer, currentCommit, consts.CurrentVersion(), consts.CurrentBuildCommit()) {
		done := TargetStatus{
			Status:      "succeeded",
			Message:     "已自动更新并重连至最新版本",
			TargetImage: st.TargetImage,
			UpdatedAt:   time.Now().Format(time.RFC3339),
			at:          time.Now(),
		}
		setNodeState(nodeUID, done)
		return done
	}
	if st.Status != selfupdate.StatusUpdating && !st.at.IsZero() && time.Since(st.at) > statusDisplayTTL {
		return TargetStatus{}
	}
	return st
}

// SnapshotGatewayStatus 返回指定边缘网关当前的自更新状态。
func SnapshotGatewayStatus(gatewayUID, currentVer, currentCommit string) TargetStatus {
	stateMu.RLock()
	st, ok := gatewayStates[strings.TrimSpace(gatewayUID)]
	stateMu.RUnlock()
	if !ok {
		return TargetStatus{}
	}
	if st.Status == selfupdate.StatusUpdating && currentVer != "" &&
		!selfupdate.NeedsUpdate(currentVer, currentCommit, consts.CurrentVersion(), consts.CurrentBuildCommit()) {
		done := TargetStatus{
			Status:      "succeeded",
			Message:     "已自动更新并重连至最新版本",
			TargetImage: st.TargetImage,
			UpdatedAt:   time.Now().Format(time.RFC3339),
			at:          time.Now(),
		}
		setGatewayState(gatewayUID, done)
		return done
	}
	if st.Status != selfupdate.StatusUpdating && !st.at.IsZero() && time.Since(st.at) > statusDisplayTTL {
		return TargetStatus{}
	}
	return st
}

func setNodeState(nodeUID string, st TargetStatus) {
	uid := strings.TrimSpace(nodeUID)
	if uid == "" {
		return
	}
	if st.at.IsZero() {
		st.at = time.Now()
	}
	if st.UpdatedAt == "" {
		st.UpdatedAt = st.at.Format(time.RFC3339)
	}
	stateMu.Lock()
	nodeStates[uid] = st
	stateMu.Unlock()
}

func setGatewayState(gatewayUID string, st TargetStatus) {
	uid := strings.TrimSpace(gatewayUID)
	if uid == "" {
		return
	}
	if st.at.IsZero() {
		st.at = time.Now()
	}
	if st.UpdatedAt == "" {
		st.UpdatedAt = st.at.Format(time.RFC3339)
	}
	stateMu.Lock()
	gatewayStates[uid] = st
	stateMu.Unlock()
}

func isNodeInCooldown(nodeUID string, now time.Time) bool {
	stateMu.RLock()
	st, ok := nodeStates[strings.TrimSpace(nodeUID)]
	stateMu.RUnlock()
	if !ok {
		return false
	}
	if st.Status == selfupdate.StatusUpdating && now.Sub(st.at) < 5*time.Minute {
		return true
	}
	return !st.cooldownUntil.IsZero() && now.Before(st.cooldownUntil)
}

func isGatewayInCooldown(gatewayUID string, now time.Time) bool {
	stateMu.RLock()
	st, ok := gatewayStates[strings.TrimSpace(gatewayUID)]
	stateMu.RUnlock()
	if !ok {
		return false
	}
	if st.Status == selfupdate.StatusUpdating && now.Sub(st.at) < 5*time.Minute {
		return true
	}
	return !st.cooldownUntil.IsZero() && now.Before(st.cooldownUntil)
}

func requireSuperAdminWrite(ctx context.Context) error {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return err
	}
	if !authUser.IsSuperAdmin() || !authUser.HasScope(consts.ScopeAdminWrite) {
		return gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可执行节点与网关更新操作")
	}
	return nil
}

// UpgradeNode 触发单台在线算力节点 Agent 在线自更新。
func UpgradeNode(ctx context.Context, nodeID int64, targetImage string, forceRestart bool) (*TriggerResponse, error) {
	if err := requireSuperAdminWrite(ctx); err != nil {
		return nil, err
	}
	var target *entity.Nodes
	if err := dao.Nodes.Ctx(ctx).Where(do.Nodes{Id: nodeID}).Scan(&target); err != nil || target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标算力节点不存在")
	}
	hub := tunnel.DefaultHub()
	if !hub.IsOnline(target.NodeUid) {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "目标算力节点当前离线，无法远程更新")
	}

	res, _, err := triggerSingleNode(ctx, target.Id, target.NodeUid, target.Name, targetImage, forceRestart, "manual")
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, "node.upgrade", "node", target.NodeUid, map[string]any{
		"node_id":      target.Id,
		"node_name":    target.Name,
		"status":       res.Status,
		"target_image": res.TargetImage,
	})
	return res, nil
}

// UpgradeAllNodes 启动全部待更新在线算力节点的后台金丝雀顺序滚动更新。
func UpgradeAllNodes(ctx context.Context, forceRestart bool) (*RolloutResponse, error) {
	if err := requireSuperAdminWrite(ctx); err != nil {
		return nil, err
	}
	if !agentRolloutRunning.CompareAndSwap(false, true) {
		return &RolloutResponse{
			Started: false,
			Message: "已有算力节点滚动更新任务正在执行，请等待本批完成后再试",
		}, nil
	}

	candidates, skipped, err := collectNodeCandidates(ctx, forceRestart, false)
	if err != nil {
		agentRolloutRunning.Store(false)
		return nil, err
	}
	if len(candidates) == 0 {
		agentRolloutRunning.Store(false)
		return &RolloutResponse{
			Started: false,
			Total:   0,
			UIDs:    []string{},
			Skipped: skipped,
			Message: "当前没有需要更新且具备自更新能力的在线算力节点",
		}, nil
	}

	uids := make([]string, 0, len(candidates))
	for _, c := range candidates {
		uids = append(uids, c.NodeUid)
	}
	audit.Record(ctx, "node.upgrade_all", "node", "batch", map[string]any{
		"count":         len(uids),
		"node_uids":     uids,
		"force_restart": forceRestart,
	})

	go runNodeCanaryRollout(candidates, forceRestart, "manual_batch")

	return &RolloutResponse{
		Started: true,
		Total:   len(uids),
		UIDs:    uids,
		Skipped: skipped,
		Message: fmt.Sprintf("已启动金丝雀顺序滚动更新：共 %d 台算力节点（单台确认恢复后再升下一台）", len(uids)),
	}, nil
}

// UpgradeGateway 触发单台在线边缘网关在线自更新。
func UpgradeGateway(ctx context.Context, gatewayID int64, targetImage string, forceRestart bool) (*TriggerResponse, error) {
	if err := requireSuperAdminWrite(ctx); err != nil {
		return nil, err
	}
	var target *entity.EdgeGateways
	if err := dao.EdgeGateways.Ctx(ctx).Where(do.EdgeGateways{Id: gatewayID}).Scan(&target); err != nil || target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标边缘网关不存在")
	}
	gwHub := tunnel.DefaultGatewayHub()
	if !gwHub.IsOnline(target.GatewayUid) {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "目标边缘网关当前离线，无法远程更新")
	}

	res, _, err := triggerSingleGateway(ctx, target.Id, target.GatewayUid, target.Name, targetImage, forceRestart, "manual")
	if err != nil {
		return nil, err
	}
	audit.Record(ctx, "gateway.upgrade", "gateway", target.GatewayUid, map[string]any{
		"gateway_id":   target.Id,
		"gateway_name": target.Name,
		"status":       res.Status,
		"target_image": res.TargetImage,
	})
	return res, nil
}

// UpgradeAllGateways 启动全部待更新在线边缘网关的后台顺序滚动更新。
func UpgradeAllGateways(ctx context.Context, forceRestart bool) (*RolloutResponse, error) {
	if err := requireSuperAdminWrite(ctx); err != nil {
		return nil, err
	}
	if !gatewayRolloutRunning.CompareAndSwap(false, true) {
		return &RolloutResponse{
			Started: false,
			Message: "已有边缘网关滚动更新任务正在执行，请等待本批完成后再试",
		}, nil
	}

	candidates, skipped, err := collectGatewayCandidates(ctx, forceRestart, false)
	if err != nil {
		gatewayRolloutRunning.Store(false)
		return nil, err
	}
	if len(candidates) == 0 {
		gatewayRolloutRunning.Store(false)
		return &RolloutResponse{
			Started: false,
			Total:   0,
			UIDs:    []string{},
			Skipped: skipped,
			Message: "当前没有需要更新且具备自更新能力的在线边缘网关",
		}, nil
	}

	uids := make([]string, 0, len(candidates))
	for _, c := range candidates {
		uids = append(uids, c.GatewayUid)
	}
	audit.Record(ctx, "gateway.upgrade_all", "gateway", "batch", map[string]any{
		"count":         len(uids),
		"gateway_uids":  uids,
		"force_restart": forceRestart,
	})

	go runGatewayCanaryRollout(candidates, forceRestart, "manual_batch")

	return &RolloutResponse{
		Started: true,
		Total:   len(uids),
		UIDs:    uids,
		Skipped: skipped,
		Message: fmt.Sprintf("已启动边缘网关顺序滚动更新：共 %d 台（逐台排空升级并确认重连恢复）", len(uids)),
	}, nil
}

// Start 启动 Hub 集群版本心跳注册与后台自动更新巡检协程（幂等仅启动一次）。
func Start(ctx context.Context) {
	startOnce.Do(func() {
		go runHubRegistryLoop(ctx)
		go runAutoUpdateLoop(ctx)
	})
}

// NotifyAgentVersionObserved 在算力节点重连/心跳携带版本信息时被调用：
// 若版本与当前 Hub 不一致且已开启自动更新，则通过短防抖窗聚合并触发一次集群共识检查与串行滚动升级。
func NotifyAgentVersionObserved(ctx context.Context, nodeUID, version, commit string, selfUpdateCapable bool) {
	if !selfUpdateCapable || IsHubDraining() {
		return
	}
	cfg := CurrentConfig()
	if !cfg.AutoUpdateAgent {
		return
	}
	if !selfupdate.NeedsUpdate(version, commit, consts.CurrentVersion(), consts.CurrentBuildCommit()) {
		return
	}
	if isNodeInCooldown(nodeUID, time.Now()) {
		return
	}
	scheduleConnectTriggeredScan(ctx, "agent:"+nodeUID)
}

// NotifyGatewayVersionObserved 在边缘网关重连/心跳携带版本信息时被调用：
// 若版本与当前 Hub 不一致且已开启自动更新，则通过短防抖窗聚合并触发一次集群共识检查与串行滚动升级。
func NotifyGatewayVersionObserved(ctx context.Context, gatewayUID, version, commit string, selfUpdateCapable bool) {
	if !selfUpdateCapable || IsHubDraining() {
		return
	}
	cfg := CurrentConfig()
	if !cfg.AutoUpdateGateway {
		return
	}
	if !selfupdate.NeedsUpdate(version, commit, consts.CurrentVersion(), consts.CurrentBuildCommit()) {
		return
	}
	if isGatewayInCooldown(gatewayUID, time.Now()) {
		return
	}
	scheduleConnectTriggeredScan(ctx, "gateway:"+gatewayUID)
}

// scheduleConnectTriggeredScan 通过 15 秒防抖定时器将同一批重连上来的旧版节点/网关合并为一次串行滚动升级，
// 既避免升级后干等 10 分钟定时巡检，又防止零碎拆批。
func scheduleConnectTriggeredScan(_ context.Context, source string) {
	if pipelineRolloutRunning.Load() || agentRolloutRunning.Load() || gatewayRolloutRunning.Load() {
		return
	}
	connectDebounceMu.Lock()
	defer connectDebounceMu.Unlock()
	if connectDebounceTimer != nil {
		connectDebounceTimer.Reset(connectDebounceDur)
		return
	}
	connectDebounceTimer = time.AfterFunc(connectDebounceDur, func() {
		connectDebounceMu.Lock()
		connectDebounceTimer = nil
		connectDebounceMu.Unlock()
		bgCtx := context.Background()
		g.Log().Infof(bgCtx, "重连版本对账防抖窗口就绪（触发源=%s），开始检查多 Hub 版本共识并编排滚动更新", source)
		runAutoUpdateScanOnce(bgCtx, CurrentConfig())
	})
}

func runAutoUpdateLoop(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(startupGraceDelay):
	}

	lastRun := time.Time{}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		cfg := CurrentConfig()
		interval := time.Duration(cfg.CheckIntervalMin) * time.Minute
		if (cfg.AutoUpdateAgent || cfg.AutoUpdateGateway) && (lastRun.IsZero() || time.Since(lastRun) >= interval) {
			if runAutoUpdateScanOnce(ctx, cfg) {
				lastRun = time.Now()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// runAutoUpdateScanOnce 执行一次带多 Hub 版本共识门禁、维护时间窗检查与“先 Gateway 后 Agent 严格串行”的后台自动更新巡检。
// 返回 true 表示本次已完成检查/启动（推进定时周期），返回 false 表示因 Hub 尚未齐平需在下一个 30s 周期快速复查。
func runAutoUpdateScanOnce(ctx context.Context, cfg Config) bool {
	if !cfg.AutoUpdateAgent && !cfg.AutoUpdateGateway {
		return true
	}
	if IsHubDraining() {
		return false
	}
	ready, reason, _ := CheckHubClusterConsensus(ctx)
	if !ready {
		g.Log().Infof(ctx, "多 Hub 版本共识门禁暂缓自动更新：%s", reason)
		return false
	}
	if !IsWithinMaintenanceWindow(cfg.MaintenanceWindow, time.Now()) {
		g.Log().Debugf(ctx, "当前时间不在自动更新维护时间窗(%s)内，跳过本次自动巡检", cfg.MaintenanceWindow)
		return true
	}
	if pipelineRolloutRunning.Load() || agentRolloutRunning.Load() || gatewayRolloutRunning.Load() {
		return true
	}
	if !acquireDistributedScanLock(ctx) {
		return true
	}

	var gwCandidates []gatewayCandidate
	var nodeCandidates []nodeCandidate
	if cfg.AutoUpdateGateway {
		if list, _, err := collectGatewayCandidates(ctx, false, true); err == nil {
			gwCandidates = list
		}
	}
	if cfg.AutoUpdateAgent {
		if list, _, err := collectNodeCandidates(ctx, false, true); err == nil {
			nodeCandidates = list
		}
	}
	if len(gwCandidates) == 0 && len(nodeCandidates) == 0 {
		return true
	}
	if !pipelineRolloutRunning.CompareAndSwap(false, true) {
		return true
	}

	g.Log().Infof(ctx, "多 Hub 版本已齐平，启动严格串行滚动更新流水线：边缘网关 %d 台 → 算力节点 %d 台",
		len(gwCandidates), len(nodeCandidates))
	go runSerializedAutoRollout(gwCandidates, nodeCandidates, "auto")
	return true
}

// runSerializedAutoRollout 严格按照「先逐台滚动边缘网关 → 全部确认健康后再逐台滚动算力节点」的串行顺序执行，
// 杜绝网关与算力节点同时重启叠加抖动；任一阶段触发熔断时立即中止后续阶段。
func runSerializedAutoRollout(gwCandidates []gatewayCandidate, nodeCandidates []nodeCandidate, reason string) {
	defer pipelineRolloutRunning.Store(false)
	ctx := context.Background()

	if len(gwCandidates) > 0 {
		if gatewayRolloutRunning.CompareAndSwap(false, true) {
			ok := runGatewayCanaryRolloutSync(gwCandidates, false, reason)
			gatewayRolloutRunning.Store(false)
			if !ok {
				g.Log().Warningf(ctx, "串行自动更新熔断：边缘网关滚动阶段未全部成功，暂停后续算力节点更新")
				return
			}
			if len(nodeCandidates) > 0 && postRestoreSettle > 0 {
				time.Sleep(postRestoreSettle)
			}
		}
	}

	if len(nodeCandidates) > 0 {
		if agentRolloutRunning.CompareAndSwap(false, true) {
			_ = runNodeCanaryRolloutSync(nodeCandidates, false, reason)
			agentRolloutRunning.Store(false)
		}
	}
}

func acquireDistributedScanLock(ctx context.Context) bool {
	rc := redisclient.Default()
	if rc == nil {
		return true
	}
	lCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ok, err := rc.SetNX(lCtx, distributedLockKey, fmt.Sprintf("%d", time.Now().Unix()), 3*time.Minute).Result()
	if err != nil {
		return true
	}
	return ok
}

type nodeCandidate struct {
	NodeID  int64
	NodeUid string
	Name    string
}

type gatewayCandidate struct {
	GatewayID  int64
	GatewayUid string
	Name       string
}

func collectNodeCandidates(ctx context.Context, forceRestart, respectCooldown bool) ([]nodeCandidate, int, error) {
	var rows []*entity.Nodes
	if err := dao.Nodes.Ctx(ctx).OrderAsc(dao.Nodes.Columns().Id).Scan(&rows); err != nil {
		return nil, 0, gerror.Wrap(err, "查询算力节点列表失败")
	}
	hub := tunnel.DefaultHub()
	hubVer := consts.CurrentVersion()
	hubCommit := consts.CurrentBuildCommit()
	now := time.Now()

	out := make([]nodeCandidate, 0)
	skipped := 0
	for _, n := range rows {
		if !hub.IsOnline(n.NodeUid) {
			skipped++
			continue
		}
		meta, _ := hub.AgentMeta(n.NodeUid)
		ver := meta.AgentVersion
		commit := meta.BuildCommit
		capable := meta.SelfUpdateCapable
		if ver == "" {
			// 回退解析持久化元数据（兼容刚建连尚未收到带版本心跳的瞬态窗口）
			dbMeta := ParseMetaFromJSON(n.MetricsJson)
			ver = dbMeta.Version
			commit = dbMeta.BuildCommit
			if !capable {
				capable = dbMeta.SelfUpdateCapable
			}
		}
		if !capable {
			skipped++
			continue
		}
		if !forceRestart && !selfupdate.NeedsUpdate(ver, commit, hubVer, hubCommit) {
			skipped++
			continue
		}
		if respectCooldown && isNodeInCooldown(n.NodeUid, now) {
			skipped++
			continue
		}
		out = append(out, nodeCandidate{NodeID: n.Id, NodeUid: n.NodeUid, Name: n.Name})
	}
	return out, skipped, nil
}

func collectGatewayCandidates(ctx context.Context, forceRestart, respectCooldown bool) ([]gatewayCandidate, int, error) {
	var rows []*entity.EdgeGateways
	if err := dao.EdgeGateways.Ctx(ctx).OrderAsc(dao.EdgeGateways.Columns().Id).Scan(&rows); err != nil {
		return nil, 0, gerror.Wrap(err, "查询边缘网关列表失败")
	}
	gwHub := tunnel.DefaultGatewayHub()
	hubVer := consts.CurrentVersion()
	hubCommit := consts.CurrentBuildCommit()
	now := time.Now()

	out := make([]gatewayCandidate, 0)
	skipped := 0
	for _, gw := range rows {
		if !gwHub.IsOnline(gw.GatewayUid) {
			skipped++
			continue
		}
		meta, _ := gwHub.GatewayMeta(gw.GatewayUid)
		ver := firstNonEmpty(meta.Version, gw.Version)
		commit := meta.BuildCommit
		capable := meta.SelfUpdateCapable
		if commit == "" || !capable {
			dbMeta := ParseMetaFromJSON(gw.MetricsJson)
			if commit == "" {
				commit = dbMeta.BuildCommit
			}
			if !capable {
				capable = dbMeta.SelfUpdateCapable
			}
		}
		if !capable {
			skipped++
			continue
		}
		if !forceRestart && !selfupdate.NeedsUpdate(ver, commit, hubVer, hubCommit) {
			skipped++
			continue
		}
		if respectCooldown && isGatewayInCooldown(gw.GatewayUid, now) {
			skipped++
			continue
		}
		out = append(out, gatewayCandidate{GatewayID: gw.Id, GatewayUid: gw.GatewayUid, Name: gw.Name})
	}
	return out, skipped, nil
}

func triggerSingleNode(ctx context.Context, nodeID int64, nodeUID, nodeName, targetImage string, forceRestart bool, reason string) (*TriggerResponse, bool, error) {
	stateMu.RLock()
	cur := nodeStates[nodeUID]
	stateMu.RUnlock()
	if cur.Status == selfupdate.StatusUpdating && time.Since(cur.at) < 4*time.Minute {
		return nil, false, gerror.NewCode(gcode.CodeBusinessValidationFailed, "该算力节点正在更新中，请稍候片刻")
	}

	cfg := CurrentConfig()
	effImage := strings.TrimSpace(targetImage)
	if effImage == "" {
		effImage = cfg.AgentImageOverride
	}

	autoDrained := false
	hooks := getNodeUpgradeHooks()
	if hooks.PrepareNode != nil && nodeID > 0 {
		setNodeState(nodeUID, TargetStatus{
			Status:      selfupdate.StatusUpdating,
			Message:     "更新前正在自动排空并零停机迁移本节点应用至同池健康节点...",
			TargetImage: effImage,
			at:          time.Now(),
		})
		drained, deferred, summary, prepErr := hooks.PrepareNode(ctx, nodeID, nodeUID, nodeName, reason, cfg)
		if prepErr != nil {
			msg := fmt.Sprintf("更新前排空迁移应用失败（已保留原节点服务并熔断更新）：%v", prepErr)
			setNodeState(nodeUID, TargetStatus{
				Status:        "failed",
				Message:       msg,
				TargetImage:   effImage,
				at:            time.Now(),
				cooldownUntil: time.Now().Add(failureCooldown),
			})
			return nil, false, gerror.New(msg)
		}
		if deferred {
			msg := firstNonEmpty(summary, "单节点池当前存在活跃连接，已延后本次自动更新")
			setNodeState(nodeUID, TargetStatus{
				Status:      "deferred",
				Message:     msg,
				TargetImage: effImage,
				at:          time.Now(),
			})
			g.Log().Infof(ctx, "算力节点 %s (%s) 延后本次自动更新: %s", nodeName, nodeUID, msg)
			return &TriggerResponse{
				Status:      "deferred",
				Message:     msg,
				TargetImage: effImage,
			}, false, nil
		}
		autoDrained = drained
		if strings.TrimSpace(summary) != "" {
			g.Log().Infof(ctx, "算力节点 %s (%s) 更新前排空准备完成: %s", nodeName, nodeUID, summary)
		}
	}

	setNodeState(nodeUID, TargetStatus{
		Status:      selfupdate.StatusUpdating,
		Message:     "正在拉取最新镜像并准备重建 Agent 容器...",
		TargetImage: effImage,
		at:          time.Now(),
	})

	req := tunnel.SelfUpdateRequest{
		TargetImage:   effImage,
		TargetVersion: consts.CurrentVersion(),
		TargetCommit:  consts.CurrentBuildCommit(),
		ForcePull:     true,
		ForceRestart:  forceRestart,
		Reason:        reason,
	}
	res, err := callNodeSelfUpdateFn(ctx, nodeUID, req)
	if err != nil {
		if autoDrained {
			restoreNodeAfterUpgrade(context.Background(), nodeID, nodeUID, nodeName, reason+"_trigger_failed")
		}
		msg := friendlySelfUpdateErr(err, "Agent")
		setNodeState(nodeUID, TargetStatus{
			Status:        "failed",
			Message:       msg,
			TargetImage:   effImage,
			at:            time.Now(),
			cooldownUntil: time.Now().Add(failureCooldown),
		})
		return nil, false, gerror.New(msg)
	}

	now := time.Now()
	switch res.Status {
	case selfupdate.StatusUpToDate:
		if autoDrained {
			restoreNodeAfterUpgrade(context.Background(), nodeID, nodeUID, nodeName, reason+"_up_to_date")
			autoDrained = false
		}
		setNodeState(nodeUID, TargetStatus{
			Status:        selfupdate.StatusUpToDate,
			Message:       firstNonEmpty(res.Message, "当前运行镜像已是最新摘要"),
			TargetImage:   res.TargetImage,
			at:            now,
			cooldownUntil: now.Add(upToDateCooldown),
		})
	case selfupdate.StatusUnsupported:
		if autoDrained {
			restoreNodeAfterUpgrade(context.Background(), nodeID, nodeUID, nodeName, reason+"_unsupported")
			autoDrained = false
		}
		setNodeState(nodeUID, TargetStatus{
			Status:        selfupdate.StatusUnsupported,
			Message:       firstNonEmpty(res.Message, "当前环境不支持自动更新"),
			TargetImage:   res.TargetImage,
			at:            now,
			cooldownUntil: now.Add(failureCooldown),
		})
	default:
		msg := firstNonEmpty(res.Message, "已启动容器替换，等待 Agent 以新版本重连...")
		if autoDrained {
			msg += "（应用已平滑迁出至同池健康节点，恢复后自动解除排空）"
		}
		setNodeState(nodeUID, TargetStatus{
			Status:      selfupdate.StatusUpdating,
			Message:     msg,
			TargetImage: res.TargetImage,
			at:          now,
		})
		if reason == "manual" {
			drainedForWatcher := autoDrained
			go func() {
				ok := watchNodeRecoveryFn(nodeUID, nodeName, time.Duration(cfg.CanaryWaitSec)*time.Second)
				if drainedForWatcher {
					restoreNodeAfterUpgrade(context.Background(), nodeID, nodeUID, nodeName, restoreReason("manual", ok))
				}
			}()
		}
	}

	return &TriggerResponse{
		Status:      res.Status,
		Method:      res.Method,
		Message:     res.Message,
		TargetImage: res.TargetImage,
	}, autoDrained, nil
}

func triggerSingleGateway(ctx context.Context, gatewayID int64, gatewayUID, gatewayName, targetImage string, forceRestart bool, reason string) (*TriggerResponse, bool, error) {
	stateMu.RLock()
	cur := gatewayStates[gatewayUID]
	stateMu.RUnlock()
	if cur.Status == selfupdate.StatusUpdating && time.Since(cur.at) < 4*time.Minute {
		return nil, false, gerror.NewCode(gcode.CodeBusinessValidationFailed, "该边缘网关正在更新中，请稍候片刻")
	}

	cfg := CurrentConfig()
	effImage := strings.TrimSpace(targetImage)
	if effImage == "" {
		effImage = cfg.GatewayImageOverride
	}

	autoDrained := false
	hooks := getGatewayUpgradeHooks()
	if hooks.PrepareGateway != nil && gatewayID > 0 {
		setGatewayState(gatewayUID, TargetStatus{
			Status:      selfupdate.StatusUpdating,
			Message:     "更新前正在标记排空（/health 返回 503）并等待前置反代摘流与长连接排空...",
			TargetImage: effImage,
			at:          time.Now(),
		})
		drained, deferred, summary, prepErr := hooks.PrepareGateway(ctx, gatewayID, gatewayUID, gatewayName, reason, cfg)
		if prepErr != nil {
			msg := fmt.Sprintf("更新前边缘网关排空失败（已恢复接流并熔断更新）：%v", prepErr)
			setGatewayState(gatewayUID, TargetStatus{
				Status:        "failed",
				Message:       msg,
				TargetImage:   effImage,
				at:            time.Now(),
				cooldownUntil: time.Now().Add(failureCooldown),
			})
			return nil, false, gerror.New(msg)
		}
		if deferred {
			msg := firstNonEmpty(summary, "单台边缘网关当前存在活跃长连接，已延后本次自动更新")
			setGatewayState(gatewayUID, TargetStatus{
				Status:      "deferred",
				Message:     msg,
				TargetImage: effImage,
				at:          time.Now(),
			})
			g.Log().Infof(ctx, "边缘网关 %s (%s) 延后本次自动更新: %s", gatewayName, gatewayUID, msg)
			return &TriggerResponse{
				Status:      "deferred",
				Message:     msg,
				TargetImage: effImage,
			}, false, nil
		}
		autoDrained = drained
		if strings.TrimSpace(summary) != "" {
			g.Log().Infof(ctx, "边缘网关 %s (%s) 更新前排空准备完成: %s", gatewayName, gatewayUID, summary)
		}
	}

	setGatewayState(gatewayUID, TargetStatus{
		Status:      selfupdate.StatusUpdating,
		Message:     "正在拉取最新镜像并准备排空重建网关容器...",
		TargetImage: effImage,
		at:          time.Now(),
	})

	req := tunnel.SelfUpdateRequest{
		TargetImage:   effImage,
		TargetVersion: consts.CurrentVersion(),
		TargetCommit:  consts.CurrentBuildCommit(),
		ForcePull:     true,
		ForceRestart:  forceRestart,
		Reason:        reason,
	}
	res, err := callGatewaySelfUpdateFn(ctx, gatewayUID, req)
	if err != nil {
		if autoDrained {
			restoreGatewayAfterUpgrade(context.Background(), gatewayID, gatewayUID, gatewayName, reason+"_trigger_failed")
		}
		msg := friendlySelfUpdateErr(err, "边缘网关")
		setGatewayState(gatewayUID, TargetStatus{
			Status:        "failed",
			Message:       msg,
			TargetImage:   effImage,
			at:            time.Now(),
			cooldownUntil: time.Now().Add(failureCooldown),
		})
		return nil, false, gerror.New(msg)
	}

	now := time.Now()
	switch res.Status {
	case selfupdate.StatusUpToDate:
		if autoDrained {
			restoreGatewayAfterUpgrade(context.Background(), gatewayID, gatewayUID, gatewayName, reason+"_up_to_date")
			autoDrained = false
		}
		setGatewayState(gatewayUID, TargetStatus{
			Status:        selfupdate.StatusUpToDate,
			Message:       firstNonEmpty(res.Message, "当前网关镜像已是最新摘要"),
			TargetImage:   res.TargetImage,
			at:            now,
			cooldownUntil: now.Add(upToDateCooldown),
		})
	case selfupdate.StatusUnsupported:
		if autoDrained {
			restoreGatewayAfterUpgrade(context.Background(), gatewayID, gatewayUID, gatewayName, reason+"_unsupported")
			autoDrained = false
		}
		setGatewayState(gatewayUID, TargetStatus{
			Status:        selfupdate.StatusUnsupported,
			Message:       firstNonEmpty(res.Message, "当前网关未挂载 /var/run/docker.sock"),
			TargetImage:   res.TargetImage,
			at:            now,
			cooldownUntil: now.Add(failureCooldown),
		})
	default:
		msg := firstNonEmpty(res.Message, "已启动排空替换，等待边缘网关重连上线...")
		if autoDrained {
			msg += "（已提前摘流并排空长连接，重连后将自动恢复接流）"
		}
		setGatewayState(gatewayUID, TargetStatus{
			Status:      selfupdate.StatusUpdating,
			Message:     msg,
			TargetImage: res.TargetImage,
			at:          now,
		})
		if reason == "manual" {
			drainedForWatcher := autoDrained
			go func() {
				ok := watchGatewayRecoveryFn(gatewayUID, gatewayName, time.Duration(cfg.CanaryWaitSec)*time.Second)
				if drainedForWatcher {
					restoreGatewayAfterUpgrade(context.Background(), gatewayID, gatewayUID, gatewayName, restoreReason("manual", ok))
				}
			}()
		}
	}

	return &TriggerResponse{
		Status:      res.Status,
		Method:      res.Method,
		Message:     res.Message,
		TargetImage: res.TargetImage,
	}, autoDrained, nil
}

func runNodeCanaryRollout(candidates []nodeCandidate, forceRestart bool, reason string) {
	defer agentRolloutRunning.Store(false)
	_ = runNodeCanaryRolloutSync(candidates, forceRestart, reason)
}

func runNodeCanaryRolloutSync(candidates []nodeCandidate, forceRestart bool, reason string) bool {
	ctx := context.Background()
	waitDur := time.Duration(CurrentConfig().CanaryWaitSec) * time.Second

	for idx, c := range candidates {
		g.Log().Infof(ctx, "算力节点滚动更新 [%d/%d]：开始更新 %s (%s)", idx+1, len(candidates), c.Name, c.NodeUid)
		res, autoDrained, err := triggerSingleNode(ctx, c.NodeID, c.NodeUid, c.Name, "", forceRestart, reason)
		if err != nil {
			g.Log().Warningf(ctx, "算力节点滚动更新熔断：节点 %s (%s) 触发失败: %v", c.Name, c.NodeUid, err)
			return false
		}
		if res.Status == selfupdate.StatusUpToDate || res.Status == selfupdate.StatusUnsupported || res.Status == "deferred" {
			continue
		}
		ok := watchNodeRecoveryFn(c.NodeUid, c.Name, waitDur)
		if autoDrained {
			restoreNodeAfterUpgrade(ctx, c.NodeID, c.NodeUid, c.Name, restoreReason(reason, ok))
		}
		if !ok {
			g.Log().Warningf(ctx, "算力节点金丝雀滚动更新熔断：节点 %s (%s) 未在 %s 内确认恢复，暂停后续批次", c.Name, c.NodeUid, waitDur)
			return false
		}
		// 若刚恢复了自动排空的节点且后续还有同池节点待升级，短暂停顿以确保新上线 Agent 与边缘网关数据隧道完全就绪
		if autoDrained && idx+1 < len(candidates) && postRestoreSettle > 0 {
			time.Sleep(postRestoreSettle)
		}
	}
	return true
}

func runGatewayCanaryRollout(candidates []gatewayCandidate, forceRestart bool, reason string) {
	defer gatewayRolloutRunning.Store(false)
	_ = runGatewayCanaryRolloutSync(candidates, forceRestart, reason)
}

func runGatewayCanaryRolloutSync(candidates []gatewayCandidate, forceRestart bool, reason string) bool {
	ctx := context.Background()
	waitDur := time.Duration(CurrentConfig().CanaryWaitSec) * time.Second

	for idx, c := range candidates {
		g.Log().Infof(ctx, "边缘网关滚动更新 [%d/%d]：开始更新 %s (%s)", idx+1, len(candidates), c.Name, c.GatewayUid)
		res, autoDrained, err := triggerSingleGateway(ctx, c.GatewayID, c.GatewayUid, c.Name, "", forceRestart, reason)
		if err != nil {
			g.Log().Warningf(ctx, "边缘网关滚动更新熔断：网关 %s (%s) 触发失败: %v", c.Name, c.GatewayUid, err)
			return false
		}
		if res.Status == selfupdate.StatusUpToDate || res.Status == selfupdate.StatusUnsupported || res.Status == "deferred" {
			continue
		}
		ok := watchGatewayRecoveryFn(c.GatewayUid, c.Name, waitDur)
		if autoDrained {
			restoreGatewayAfterUpgrade(ctx, c.GatewayID, c.GatewayUid, c.Name, restoreReason(reason, ok))
		}
		if !ok {
			g.Log().Warningf(ctx, "边缘网关滚动更新熔断：网关 %s (%s) 未在 %s 内确认恢复，暂停后续批次", c.Name, c.GatewayUid, waitDur)
			return false
		}
		if autoDrained && idx+1 < len(candidates) && postRestoreSettle > 0 {
			time.Sleep(postRestoreSettle)
		}
	}
	return true
}

func watchNodeRecovery(nodeUID, nodeName string, timeout time.Duration) bool {
	if timeout < 20*time.Second {
		timeout = 20 * time.Second
	}
	hub := tunnel.DefaultHub()
	hubVer := consts.CurrentVersion()
	hubCommit := consts.CurrentBuildCommit()
	deadline := time.Now().Add(timeout)

	// 先等待 4s 让旧容器停机断开，避免误把旧连接当作“已恢复”
	time.Sleep(4 * time.Second)
	sawDisconnect := false

	for time.Now().Before(deadline) {
		online := hub.IsOnline(nodeUID)
		if !online {
			sawDisconnect = true
		} else {
			meta, ok := hub.AgentMeta(nodeUID)
			if ok && meta.AgentVersion != "" {
				if !selfupdate.NeedsUpdate(meta.AgentVersion, meta.BuildCommit, hubVer, hubCommit) {
					setNodeState(nodeUID, TargetStatus{
						Status:  "succeeded",
						Message: fmt.Sprintf("已更新至 v%s", strings.TrimPrefix(meta.AgentVersion, "v")),
						at:      time.Now(),
					})
					return true
				}
				// 如果曾经断开又以相同版本重连，可能是强制重启同版本场景，允许视为已恢复
				if sawDisconnect && hubCommit == "" && meta.AgentVersion == hubVer {
					setNodeState(nodeUID, TargetStatus{
						Status:  "succeeded",
						Message: fmt.Sprintf("已重建并恢复在线（v%s）", strings.TrimPrefix(meta.AgentVersion, "v")),
						at:      time.Now(),
					})
					return true
				}
			}
		}
		time.Sleep(3 * time.Second)
	}

	setNodeState(nodeUID, TargetStatus{
		Status:        "failed",
		Message:       fmt.Sprintf("节点 %s 更新超时未确认新版本上线（可能已自动回滚旧容器，请检查宿主机日志）", firstNonEmpty(nodeName, nodeUID)),
		at:            time.Now(),
		cooldownUntil: time.Now().Add(failureCooldown),
	})
	return false
}

func watchGatewayRecovery(gatewayUID, gatewayName string, timeout time.Duration) bool {
	if timeout < 20*time.Second {
		timeout = 20 * time.Second
	}
	gwHub := tunnel.DefaultGatewayHub()
	hubVer := consts.CurrentVersion()
	hubCommit := consts.CurrentBuildCommit()
	deadline := time.Now().Add(timeout)

	time.Sleep(4 * time.Second)
	sawDisconnect := false

	for time.Now().Before(deadline) {
		online := gwHub.IsOnline(gatewayUID)
		if !online {
			sawDisconnect = true
		} else {
			meta, ok := gwHub.GatewayMeta(gatewayUID)
			if ok && meta.Version != "" {
				if !selfupdate.NeedsUpdate(meta.Version, meta.BuildCommit, hubVer, hubCommit) {
					setGatewayState(gatewayUID, TargetStatus{
						Status:  "succeeded",
						Message: fmt.Sprintf("已更新至 v%s", strings.TrimPrefix(meta.Version, "v")),
						at:      time.Now(),
					})
					return true
				}
				if sawDisconnect && hubCommit == "" && meta.Version == hubVer {
					setGatewayState(gatewayUID, TargetStatus{
						Status:  "succeeded",
						Message: fmt.Sprintf("已重建并恢复在线（v%s）", strings.TrimPrefix(meta.Version, "v")),
						at:      time.Now(),
					})
					return true
				}
			}
		}
		time.Sleep(3 * time.Second)
	}

	setGatewayState(gatewayUID, TargetStatus{
		Status:        "failed",
		Message:       fmt.Sprintf("边缘网关 %s 更新超时未确认新版本上线（可能已自动回滚旧容器）", firstNonEmpty(gatewayName, gatewayUID)),
		at:            time.Now(),
		cooldownUntil: time.Now().Add(failureCooldown),
	})
	return false
}

// PersistedMeta 描述从 nodes.metrics_json 或 edge_gateways.metrics_json 中解析出的版本与自更新能力快照。
type PersistedMeta struct {
	Version           string
	BuildCommit       string
	RunningImage      string
	SelfUpdateCapable bool
	SelfUpdateMethod  string
	SelfUpdateHint    string
}

// ParseMetaFromJSON 从 metrics_json 字符串中安全提取版本与自更新能力元数据（兼容旧版节点空 JSON）。
func ParseMetaFromJSON(raw string) PersistedMeta {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return PersistedMeta{}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return PersistedMeta{}
	}
	return ParseMetaFromMap(m)
}

// ParseMetaFromMap 从已反序列化的 metrics map 中提取版本与自更新能力元数据。
func ParseMetaFromMap(m map[string]any) PersistedMeta {
	if len(m) == 0 {
		return PersistedMeta{}
	}
	out := PersistedMeta{
		Version:          strField(m, "_agent_version"),
		BuildCommit:      strField(m, "_build_commit"),
		RunningImage:     strField(m, "_running_image"),
		SelfUpdateMethod: strField(m, "_self_update_method"),
		SelfUpdateHint:   strField(m, "_self_update_hint"),
	}
	if b, ok := m["_self_update_capable"].(bool); ok {
		out.SelfUpdateCapable = b
	}
	return out
}

func strField(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func friendlySelfUpdateErr(err error, component string) string {
	raw := strings.TrimSpace(err.Error())
	if strings.Contains(raw, "未知控制指令") || strings.Contains(raw, "不支持的下行指令") {
		return fmt.Sprintf("该%s仍为旧版程序，尚未内置在线自更新指令，请先手动拉取一次最新镜像后即可支持后续自动更新", component)
	}
	return raw
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
