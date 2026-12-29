package node

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/service/resourcehistory"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	// 默认同一节点心跳落库最小间隔（秒）。
	// Agent 每 10s 上报一次心跳，默认 15s 节流可将稳态 PG 写入频次减半（约每 20s 写一次），
	// 同时远小于看板 60s 指标新鲜度窗口与故障转移 30s 宽限期。
	defaultHeartbeatDBIntervalSec = 15
	// 单次节点状态/心跳写库超时上限，避免慢盘 fsync 长期占住数据库连接。
	defaultHeartbeatDBTimeoutSec = 5
)

type nodeWriteKind int

const (
	nodeWriteNone nodeWriteKind = iota
	nodeWriteHeartbeat
	nodeWriteOffline
)

type nodeWriteEvent struct {
	kind   nodeWriteKind
	at     *gtime.Time
	hb     tunnel.HeartbeatPayload
	hasMet bool
	force  bool // 状态切换、指标有无变化或架构变化时跳过节流立即落库
}

type nodeWriteSlot struct {
	inFlight         bool
	pending          *nodeWriteEvent
	lastWriteAt      time.Time
	lastPersisted    string
	lastHasMetrics   bool
	lastArch         string
	lastVersion      string
	lastCommit       string
	lastImage        string
	lastCapable      bool
	lastMethod       string
	lastHint         string
	bootstrapCleared bool
}

type heartbeatPersistFunc func(ctx context.Context, nodeUID string, ev nodeWriteEvent, needClearBootstrap bool) (written bool, bootstrapDone bool, err error)

// heartbeatCoordinator 按节点维度串行化并合并心跳/离线写库：
// 1. 同一 nodeUID 任意时刻最多只有 1 条 UPDATE nodes 在途，彻底消除磁盘抖动时的同行行锁排队与连接雪崩；
// 2. 在途期间新到达的心跳直接覆盖 pending 槽位（仅保留最新一帧），不额外占用协程或 PG 连接；
// 3. 稳态心跳按最小间隔节流写库，高频资源采样仍立即异步写入 resourcehistory（Redis/内存）；
// 4. 离线事件与心跳共享同一串行槽位，防止旧心跳反写覆盖刚刚发生的断线 offline 状态；
// 5. 暂存接入令牌仅在节点首次上线（或重置令牌后）清理一次，避免每 10s 重复执行 DELETE system_settings。
type heartbeatCoordinator struct {
	mu           sync.Mutex
	slots        map[string]*nodeWriteSlot
	minInterval  func() time.Duration
	writeTimeout func() time.Duration
	persist      heartbeatPersistFunc
	recordHist   func(nodeUID string, at int64, metrics map[string]any)
}

var defaultHeartbeatCoord = newHeartbeatCoordinator()

func newHeartbeatCoordinator() *heartbeatCoordinator {
	return &heartbeatCoordinator{
		slots:        make(map[string]*nodeWriteSlot),
		minInterval:  heartbeatDBMinInterval,
		writeTimeout: heartbeatDBTimeout,
		persist:      persistNodeWriteToDB,
		recordHist:   resourcehistory.Record,
	}
}

func heartbeatDBMinInterval() time.Duration {
	raw := strings.TrimSpace(os.Getenv("FNDECK_HEARTBEAT_DB_INTERVAL_SEC"))
	if raw == "" {
		return defaultHeartbeatDBIntervalSec * time.Second
	}
	sec, err := strconv.Atoi(raw)
	if err != nil || sec < 0 {
		return defaultHeartbeatDBIntervalSec * time.Second
	}
	return time.Duration(sec) * time.Second
}

func heartbeatDBTimeout() time.Duration {
	raw := strings.TrimSpace(os.Getenv("FNDECK_HEARTBEAT_DB_TIMEOUT_SEC"))
	if raw == "" {
		return defaultHeartbeatDBTimeoutSec * time.Second
	}
	sec, err := strconv.Atoi(raw)
	if err != nil || sec <= 0 {
		return defaultHeartbeatDBTimeoutSec * time.Second
	}
	return time.Duration(sec) * time.Second
}

func (c *heartbeatCoordinator) slotLocked(nodeUID string) *nodeWriteSlot {
	slot, ok := c.slots[nodeUID]
	if !ok {
		slot = &nodeWriteSlot{}
		c.slots[nodeUID] = slot
	}
	return slot
}

// MarkBootstrapPending 在签发或重置节点暂存接入令牌时调用，确保节点下次上线心跳会清理该令牌。
func (c *heartbeatCoordinator) MarkBootstrapPending(nodeUID string) {
	uid := strings.TrimSpace(nodeUID)
	if uid == "" {
		return
	}
	c.mu.Lock()
	if slot, ok := c.slots[uid]; ok {
		slot.bootstrapCleared = false
	}
	c.mu.Unlock()
}

// SyncDrainingState 在超管开启或取消排空维护态时同步内存心跳槽位，防止心跳节流误判状态。
func (c *heartbeatCoordinator) SyncDrainingState(nodeUID string, draining bool) {
	uid := strings.TrimSpace(nodeUID)
	if uid == "" {
		return
	}
	c.mu.Lock()
	slot := c.slotLocked(uid)
	if draining {
		slot.lastPersisted = consts.NodeStatusDraining
	} else if slot.lastPersisted == consts.NodeStatusDraining {
		slot.lastPersisted = ""
	}
	c.mu.Unlock()
}

// Delete 移除已删除节点的内存槽位，避免长期运行后状态表泄漏。
func (c *heartbeatCoordinator) Delete(nodeUID string) {
	uid := strings.TrimSpace(nodeUID)
	if uid == "" {
		return
	}
	c.mu.Lock()
	delete(c.slots, uid)
	c.mu.Unlock()
}

// SubmitHeartbeat 处理一次节点心跳上报：
// 资源历史采样立即异步落 Redis/内存；主库 UPDATE 按单节点防重入 + 节流规则执行。
func (c *heartbeatCoordinator) SubmitHeartbeat(nodeUID string, hb tunnel.HeartbeatPayload) {
	uid := strings.TrimSpace(nodeUID)
	if uid == "" {
		return
	}
	now := gtime.Now()
	hasMetrics := len(hb.Metrics) > 0
	if hasMetrics && c.recordHist != nil {
		c.recordHist(uid, now.Unix(), hb.Metrics)
	}

	c.mu.Lock()
	slot := c.slotLocked(uid)
	// 状态从未上线/离线转为在线、指标从无到有（如建连空心跳紧跟首帧指标）或从有到无、架构或版本变更时均立即落库
	verChanged := (hb.AgentVersion != "" && hb.AgentVersion != slot.lastVersion) ||
		(hb.BuildCommit != "" && hb.BuildCommit != slot.lastCommit) ||
		(hb.RunningImage != "" && hb.RunningImage != slot.lastImage) ||
		(hb.SelfUpdateMethod != "" && (hb.SelfUpdateMethod != slot.lastMethod || hb.SelfUpdateCapable != slot.lastCapable))
	force := slot.lastPersisted != consts.NodeStatusOnline ||
		hasMetrics != slot.lastHasMetrics ||
		(hb.Arch != "" && hb.Arch != slot.lastArch) ||
		verChanged

	// 将最近观测到的非空版本/自更新元信息合并写入待落库副本，确保建连空心跳或后续周期不丢版本快照
	if hb.AgentVersion == "" {
		hb.AgentVersion = slot.lastVersion
	}
	if hb.BuildCommit == "" {
		hb.BuildCommit = slot.lastCommit
	}
	if hb.RunningImage == "" {
		hb.RunningImage = slot.lastImage
	}
	if hb.SelfUpdateMethod == "" && hb.SelfUpdateHint == "" && !hb.SelfUpdateCapable {
		hb.SelfUpdateCapable = slot.lastCapable
		hb.SelfUpdateMethod = slot.lastMethod
		hb.SelfUpdateHint = slot.lastHint
	}

	ev := nodeWriteEvent{
		kind:   nodeWriteHeartbeat,
		at:     now,
		hb:     hb,
		hasMet: hasMetrics,
		force:  force,
	}

	if slot.inFlight {
		// 若已有在途写库，直接合并保留最新一帧；若队列里曾有未落盘的 force 心跳，继承其 force 语义
		if slot.pending != nil && slot.pending.kind == nodeWriteHeartbeat && slot.pending.force {
			ev.force = true
		}
		// 若队列里原本是离线事件，现在收到新心跳说明节点已重连，以最新在线心跳覆盖并强制刷新
		if slot.pending != nil && slot.pending.kind == nodeWriteOffline {
			ev.force = true
		}
		slot.pending = &ev
		c.mu.Unlock()
		return
	}

	minInterval := c.minInterval()
	if !ev.force && minInterval > 0 && !slot.lastWriteAt.IsZero() && now.Time.Sub(slot.lastWriteAt) < minInterval {
		c.mu.Unlock()
		return
	}

	slot.inFlight = true
	needClearBootstrap := !slot.bootstrapCleared
	c.mu.Unlock()

	c.drain(uid, ev, needClearBootstrap)
}

// SubmitOffline 处理节点断线事件，与心跳共享单节点串行槽位，确保断线状态不被延迟心跳覆盖。
func (c *heartbeatCoordinator) SubmitOffline(nodeUID string) {
	uid := strings.TrimSpace(nodeUID)
	if uid == "" {
		return
	}
	ev := nodeWriteEvent{
		kind:  nodeWriteOffline,
		at:    gtime.Now(),
		force: true,
	}

	c.mu.Lock()
	slot := c.slotLocked(uid)
	if slot.inFlight {
		slot.pending = &ev
		c.mu.Unlock()
		return
	}
	slot.inFlight = true
	c.mu.Unlock()

	c.drain(uid, ev, false)
}

func (c *heartbeatCoordinator) drain(nodeUID string, ev nodeWriteEvent, needClearBootstrap bool) {
	for {
		timeout := c.writeTimeout()
		writeCtx, cancel := context.WithTimeout(context.Background(), timeout)
		written, bootstrapDone, err := c.persist(writeCtx, nodeUID, ev, needClearBootstrap)
		cancel()
		if err != nil {
			g.Log().Warningf(context.Background(), "写入节点 %s 状态失败（已按单节点防重入保护避免锁堆积）: %v", nodeUID, err)
		}

		c.mu.Lock()
		slot, exists := c.slots[nodeUID]
		if !exists {
			c.mu.Unlock()
			return
		}
		if err == nil && written {
			if ev.kind == nodeWriteHeartbeat {
				slot.lastWriteAt = ev.at.Time
				slot.lastPersisted = consts.NodeStatusOnline
				slot.lastHasMetrics = ev.hasMet
				if ev.hb.Arch != "" {
					slot.lastArch = ev.hb.Arch
				}
				if ev.hb.AgentVersion != "" {
					slot.lastVersion = ev.hb.AgentVersion
				}
				if ev.hb.BuildCommit != "" {
					slot.lastCommit = ev.hb.BuildCommit
				}
				if ev.hb.RunningImage != "" {
					slot.lastImage = ev.hb.RunningImage
				}
				if ev.hb.SelfUpdateMethod != "" || ev.hb.SelfUpdateCapable || ev.hb.SelfUpdateHint != "" {
					slot.lastCapable = ev.hb.SelfUpdateCapable
					slot.lastMethod = ev.hb.SelfUpdateMethod
					slot.lastHint = ev.hb.SelfUpdateHint
				}
				if bootstrapDone {
					slot.bootstrapCleared = true
				}
			} else if ev.kind == nodeWriteOffline {
				slot.lastPersisted = consts.NodeStatusOffline
				slot.lastHasMetrics = false
			}
		}

		next := slot.pending
		slot.pending = nil
		if next == nil {
			slot.inFlight = false
			c.mu.Unlock()
			return
		}
		// 若刚经历写库失败（如磁盘抖动超时），普通心跳不再紧接着连环重试，交由下一周期 10s 心跳自然恢复；
		// 但离线状态切换仍尝试落库一次，避免漏标 offline。
		if err != nil && next.kind == nodeWriteHeartbeat {
			slot.inFlight = false
			c.mu.Unlock()
			return
		}
		// 若排队的是普通心跳且刚刚已写库成功并仍在节流窗口内，则无需立刻再写一次
		if err == nil && next.kind == nodeWriteHeartbeat && !next.force {
			minInterval := c.minInterval()
			if minInterval > 0 && !slot.lastWriteAt.IsZero() && next.at.Time.Sub(slot.lastWriteAt) < minInterval {
				slot.inFlight = false
				c.mu.Unlock()
				return
			}
		}
		ev = *next
		needClearBootstrap = ev.kind == nodeWriteHeartbeat && !slot.bootstrapCleared
		c.mu.Unlock()
	}
}

func persistNodeWriteToDB(ctx context.Context, nodeUID string, ev nodeWriteEvent, needClearBootstrap bool) (bool, bool, error) {
	cols := dao.Nodes.Columns()
	if ev.kind == nodeWriteOffline {
		// 排空维护态（draining）在 Agent 断线重启维护期间保持锁定，不自动覆盖为 offline，直至超管显式恢复
		_, err := dao.Nodes.Ctx(ctx).
			Where(do.Nodes{NodeUid: nodeUID}).
			WhereNot(cols.Status, consts.NodeStatusDraining).
			Data(do.Nodes{Status: consts.NodeStatusOffline}).
			Update()
		return err == nil, false, err
	}

	data := do.Nodes{
		LastHeartbeatAt: ev.at,
	}
	if ev.hb.Arch != "" {
		data.Arch = ev.hb.Arch
	}
	mergedMetrics := make(map[string]any, len(ev.hb.Metrics)+6)
	for k, v := range ev.hb.Metrics {
		mergedMetrics[k] = v
	}
	if v := strings.TrimSpace(ev.hb.AgentVersion); v != "" {
		mergedMetrics["_agent_version"] = v
	}
	if v := strings.TrimSpace(ev.hb.BuildCommit); v != "" {
		mergedMetrics["_build_commit"] = v
	}
	if v := strings.TrimSpace(ev.hb.RunningImage); v != "" {
		mergedMetrics["_running_image"] = v
	}
	if ev.hb.SelfUpdateMethod != "" || ev.hb.SelfUpdateCapable || ev.hb.SelfUpdateHint != "" {
		mergedMetrics["_self_update_capable"] = ev.hb.SelfUpdateCapable
		mergedMetrics["_self_update_method"] = strings.TrimSpace(ev.hb.SelfUpdateMethod)
		mergedMetrics["_self_update_hint"] = strings.TrimSpace(ev.hb.SelfUpdateHint)
	}
	if len(mergedMetrics) > 0 {
		if raw, err := json.Marshal(mergedMetrics); err == nil {
			data.MetricsJson = string(raw)
		}
	}
	res, err := dao.Nodes.Ctx(ctx).Where(do.Nodes{NodeUid: nodeUID}).Data(data).Update()
	if err != nil {
		return false, false, err
	}
	// 仅非排空维护态节点才由心跳自动回写为 online，避免排空中节点被 10s 心跳悄悄覆盖回可调度状态
	_, _ = dao.Nodes.Ctx(ctx).
		Where(do.Nodes{NodeUid: nodeUID}).
		WhereNot(cols.Status, consts.NodeStatusDraining).
		Data(do.Nodes{Status: consts.NodeStatusOnline}).
		Update()
	bootstrapDone := false
	if needClearBootstrap {
		if clearErr := clearPendingBootstrapToken(ctx, nodeUID); clearErr == nil {
			bootstrapDone = true
		}
	}
	if res == nil {
		return true, bootstrapDone, nil
	}
	n, _ := res.RowsAffected()
	return n > 0, bootstrapDone, nil
}
