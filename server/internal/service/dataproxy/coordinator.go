// Package dataproxy 负责 Hub 侧的数据节点 Agent 就近三协议代理编排：
//  1. 按应用绑定的托管 PG/Redis 节点解析优先承接该应用的 HTTP（:18081）、PG 线协议（:15432）与 Redis 线协议（:16379）在线代理地址；
//  2. 按最小权限原则为每个数据节点 Agent 裁剪下发数据代理快照（SHA-256 判重，无变化 0 字节跳过）；
//  3. 接收 Agent 心跳上报的精确 RU/WU 用量增量并写入计费计量器，欠费/超限/迁移冻结秒级下发拦截并踢断活跃长连接。
package dataproxy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gogf/gf/v2/frame/g"

	dpv1 "github.com/ayflying/fndeck/server/api/datapool/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	"github.com/ayflying/fndeck/server/internal/service/pgschema"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

type dataNodeExtra struct {
	MasterName     string                   `json:"master_name,omitempty"`
	ManagedMembers []dpv1.ManagedMemberMeta `json:"managed_members,omitempty"`
}

// AppDataEndpoints 汇总应用当前解析到的就近数据节点 Agent 三协议接入端点。
type AppDataEndpoints struct {
	HTTPNodeUID  string
	HTTPBaseURL  string // 不含 /data/v1
	PGNodeUID    string
	PGHost       string
	PGPort       int
	RedisNodeUID string
	RedisHost    string
	RedisPort    int
}

// HasAnyProxy 返回是否至少命中了任意一种就近 Agent 数据代理。
func (e AppDataEndpoints) HasAnyProxy() bool {
	return e.HTTPBaseURL != "" || (e.PGHost != "" && e.PGPort > 0) || (e.RedisHost != "" && e.RedisPort > 0)
}

// Equal 比较两份数据代理端点是否完全一致（用于迁移切流时判断是否需要刷新容器环境变量）。
func (e AppDataEndpoints) Equal(other AppDataEndpoints) bool {
	return e.HTTPBaseURL == other.HTTPBaseURL &&
		e.PGHost == other.PGHost && e.PGPort == other.PGPort &&
		e.RedisHost == other.RedisHost && e.RedisPort == other.RedisPort
}

// Coordinator 管理全集群数据节点 Agent 的就近数据代理快照下发与用量回收。
type Coordinator struct {
	hub *tunnel.Hub

	verSeq atomic.Int64

	hashMu       sync.Mutex
	lastSentHash map[string]string // nodeUID -> 最近成功下发的快照 SHA-256
	lastPorts    map[string][3]int // nodeUID -> 最近观测到的 [http, pg, redis] 数据代理监听端口

	schedMu    sync.Mutex
	schedTimer *time.Timer

	refreshMu       sync.Mutex
	refreshHook     AppDataRefreshFunc
	refreshInFlight map[int64]bool
	lastRefreshAt   map[int64]time.Time
}

var (
	defaultOnce sync.Once
	defaultInst *Coordinator
)

// Default 返回全局单例数据代理协调器。
func Default() *Coordinator {
	defaultOnce.Do(func() {
		defaultInst = New(tunnel.DefaultHub())
	})
	return defaultInst
}

// New 创建独立的数据代理协调器（便于单元测试）。
func New(hub *tunnel.Hub) *Coordinator {
	return &Coordinator{
		hub:             hub,
		lastSentHash:    make(map[string]string),
		lastPorts:       make(map[string][3]int),
		refreshInFlight: make(map[int64]bool),
		lastRefreshAt:   make(map[int64]time.Time),
	}
}

// StartLoop 启动低频兜底同步协程（每 20 秒检查一次，快照哈希无变化时 0 字节跳过）。
func (c *Coordinator) StartLoop(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				c.SyncAll(ctx)
			}
		}
	}()
}

// ScheduleSync 合并短时间内的高频变更（200ms 防抖），异步推送增量变化的数据代理快照。
func (c *Coordinator) ScheduleSync() {
	c.schedMu.Lock()
	defer c.schedMu.Unlock()
	if c.schedTimer != nil {
		return
	}
	c.schedTimer = time.AfterFunc(200*time.Millisecond, func() {
		c.schedMu.Lock()
		c.schedTimer = nil
		c.schedMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		c.SyncAll(ctx)
	})
}

// OnAgentConnect 在 Agent 重连上线时清理旧哈希缓存并触发异步快照同步。
func (c *Coordinator) OnAgentConnect(_ context.Context, nodeUID string) {
	c.hashMu.Lock()
	delete(c.lastSentHash, nodeUID)
	delete(c.lastPorts, nodeUID)
	c.hashMu.Unlock()
	c.ScheduleSync()
}

// OnAgentHeartbeat 处理 Agent 心跳携带的就近数据代理精确 RU/WU 增量，并在首次发现开启任意协议代理时触发快照下发。
func (c *Coordinator) OnAgentHeartbeat(ctx context.Context, nodeUID string, hb tunnel.HeartbeatPayload) {
	if len(hb.DataUsageDeltas) > 0 {
		meter := billing.DefaultMeter()
		needReSync := false
		for _, d := range hb.DataUsageDeltas {
			if d.AppID <= 0 || (d.RU <= 0 && d.WU <= 0) {
				continue
			}
			meter.RecordDataUsage(ctx, d.AppID, d.RU, d.WU)
			// 记账后立即核查该应用是否刚刚触顶限额，若是则秒级推送最新拦截态给 Agent 并强断活跃连接
			if meta, err := meter.ResolveAppOwnerMeta(ctx, d.AppID); err == nil && meta != nil {
				if reason := meter.CheckAllowed(ctx, meta.OwnerUserID, d.AppID, billing.CheckKindDataWrite); reason != nil {
					needReSync = true
				}
			}
		}
		if needReSync {
			c.ScheduleSync()
		}
	}
	if hb.DataProxyPort > 0 || hb.PGProxyPort > 0 || hb.RedisProxyPort > 0 {
		ports := [3]int{hb.DataProxyPort, hb.PGProxyPort, hb.RedisProxyPort}
		c.hashMu.Lock()
		_, synced := c.lastSentHash[nodeUID]
		prevPorts, hasPrev := c.lastPorts[nodeUID]
		portsChanged := !hasPrev || prevPorts != ports
		c.lastPorts[nodeUID] = ports
		c.hashMu.Unlock()
		if !synced || portsChanged {
			c.ScheduleSync()
		}
	}
}

// ResolveAppDataEndpoints 解析指定应用优先使用的就近数据节点 Agent 三协议接入端点（HTTP / PG / Redis）。
func (c *Coordinator) ResolveAppDataEndpoints(ctx context.Context, appRec *entity.Apps) AppDataEndpoints {
	if appRec == nil || c.hub == nil {
		return AppDataEndpoints{}
	}
	state, err := c.loadTopologyState(ctx)
	if err != nil {
		return AppDataEndpoints{}
	}
	return c.resolveEndpointsForApp(appRec, state)
}

// ResolveAppDataBaseURL 解析指定应用优先使用的就近 HTTP 数据代理基地址（不含 /data/v1）。
// 若该应用未绑定托管在在线数据代理 Agent 上的 PG/Redis，则返回空字符串（调用方平滑回退 Hub）。
func (c *Coordinator) ResolveAppDataBaseURL(ctx context.Context, appRec *entity.Apps) (nodeUID string, baseURL string) {
	ep := c.ResolveAppDataEndpoints(ctx, appRec)
	return ep.HTTPNodeUID, ep.HTTPBaseURL
}

// SyncAll 构建所有在线且开启数据代理的 Agent 快照，仅向哈希发生变化的本地会话下发 CmdSyncDataProxy。
func (c *Coordinator) SyncAll(ctx context.Context) {
	if c.hub == nil {
		return
	}
	state, err := c.loadTopologyState(ctx)
	if err != nil {
		return
	}

	hubAPIURL := resolveHubPublicBaseURL()
	byAgent := make(map[string]map[int64]tunnel.DataProxyAppEntry)

	addEntryToAgent := func(uid string, entry tunnel.DataProxyAppEntry) {
		if uid == "" {
			return
		}
		m, ok := byAgent[uid]
		if !ok {
			m = make(map[int64]tunnel.DataProxyAppEntry)
			byAgent[uid] = m
		}
		m[entry.AppID] = entry
	}

	for _, a := range state.apps {
		if a == nil || strings.TrimSpace(a.DataTokenHash) == "" {
			continue
		}
		ep := c.resolveEndpointsForApp(a, state)
		if !ep.HasAnyProxy() {
			continue
		}
		entry := c.buildAppEntry(ctx, a, state)
		if entry == nil {
			continue
		}
		addEntryToAgent(ep.HTTPNodeUID, *entry)
		addEntryToAgent(ep.PGNodeUID, *entry)
		addEntryToAgent(ep.RedisNodeUID, *entry)
	}

	// 仅对直连在本 Hub 实例且已启用任意数据代理监听的在线 Agent 下发快照（含空列表清理旧应用）
	localUIDs := c.hub.OnlineLocalNodeUIDs()
	for _, uid := range localUIDs {
		meta, ok := c.hub.AgentMeta(uid)
		if !ok || (meta.DataProxyPort <= 0 && meta.PGProxyPort <= 0 && meta.RedisProxyPort <= 0) {
			continue
		}
		var apps []tunnel.DataProxyAppEntry
		if m := byAgent[uid]; len(m) > 0 {
			apps = make([]tunnel.DataProxyAppEntry, 0, len(m))
			for _, e := range m {
				apps = append(apps, e)
			}
			sort.Slice(apps, func(i, j int) bool { return apps[i].AppID < apps[j].AppID })
		} else {
			apps = []tunnel.DataProxyAppEntry{}
		}
		snap := tunnel.DataProxySnapshot{
			Version:   0, // 计算哈希时不把递增版本号纳入，确保内容无变化 0 字节跳过
			HubAPIURL: hubAPIURL,
			Apps:      apps,
		}
		h := hashSnapshot(snap)
		c.hashMu.Lock()
		prev := c.lastSentHash[uid]
		c.hashMu.Unlock()
		if prev == h {
			continue
		}

		snap.Version = c.verSeq.Add(1)
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := c.hub.CallControl(callCtx, uid, tunnel.CmdSyncDataProxy, snap, nil)
		cancel()
		if err != nil {
			g.Log().Debugf(ctx, "下发数据代理快照至节点 %s 失败: %v", uid, err)
			continue
		}
		c.hashMu.Lock()
		c.lastSentHash[uid] = h
		c.hashMu.Unlock()
	}

	// 最新代理路由快照落稳后，自动巡检并自愈缺失或失效数据代理端点的托管应用（含休眠冷备壳）
	c.reconcileStaleAppEnvs(ctx, state)
}

type topologyState struct {
	apps          []*entity.Apps
	dataNodesByID map[int64]*entity.DataNodes
	nodeExtras    map[int64]dataNodeExtra
	defaultRedis  int64
	nodeUIDByID   map[int64]string
	wsOwnerByID   map[int64]int64
	appNodeIDs    map[int64][]int64
}

func (c *Coordinator) loadTopologyState(ctx context.Context) (*topologyState, error) {
	st := &topologyState{
		dataNodesByID: make(map[int64]*entity.DataNodes),
		nodeExtras:    make(map[int64]dataNodeExtra),
		nodeUIDByID:   make(map[int64]string),
		wsOwnerByID:   make(map[int64]int64),
		appNodeIDs:    make(map[int64][]int64),
	}
	if err := dao.Apps.Ctx(ctx).Scan(&st.apps); err != nil {
		return nil, err
	}
	var dNodes []*entity.DataNodes
	if err := dao.DataNodes.Ctx(ctx).Scan(&dNodes); err != nil {
		return nil, err
	}
	for _, dn := range dNodes {
		st.dataNodesByID[dn.Id] = dn
		var ex dataNodeExtra
		if strings.TrimSpace(dn.ExtraJson) != "" {
			_ = json.Unmarshal([]byte(dn.ExtraJson), &ex)
		}
		st.nodeExtras[dn.Id] = ex
	}

	// 查询默认 Redis 数据池下首个在线节点（用于未显式绑定 redis_node_id 的存量应用）
	var defRedisPool *entity.DataPools
	if err := dao.DataPools.Ctx(ctx).
		Where(do.DataPools{EngineType: consts.DataEngineRedis, IsDefault: true}).
		Scan(&defRedisPool); err == nil && defRedisPool != nil {
		for _, dn := range dNodes {
			if dn.PoolId == defRedisPool.Id && dn.Status == consts.NodeStatusOnline {
				st.defaultRedis = dn.Id
				break
			}
		}
	}

	var nodes []*entity.Nodes
	_ = dao.Nodes.Ctx(ctx).Fields(dao.Nodes.Columns().Id, dao.Nodes.Columns().NodeUid).Scan(&nodes)
	for _, n := range nodes {
		st.nodeUIDByID[n.Id] = n.NodeUid
	}

	var wsList []*entity.Workspaces
	_ = dao.Workspaces.Ctx(ctx).Fields(dao.Workspaces.Columns().Id, dao.Workspaces.Columns().OwnerUserId).Scan(&wsList)
	for _, ws := range wsList {
		st.wsOwnerByID[ws.Id] = ws.OwnerUserId
	}

	var deps []*entity.AppDeployments
	_ = dao.AppDeployments.Ctx(ctx).Fields(dao.AppDeployments.Columns().AppId, dao.AppDeployments.Columns().NodeId).Scan(&deps)
	for _, dep := range deps {
		if dep.AppId > 0 && dep.NodeId > 0 {
			st.appNodeIDs[dep.AppId] = append(st.appNodeIDs[dep.AppId], dep.NodeId)
		}
	}
	return st, nil
}

type proxyCandidate struct {
	nodeUID  string
	host     string
	isPG     bool
	writer   bool
	fallback bool // 最低优先级兜底（应用所在算力节点自身在线 Agent，当托管数据成员均暂不可用或外部非托管库时启用）
}

func (c *Coordinator) collectCandidatesForApp(appRec *entity.Apps, st *topologyState) []proxyCandidate {
	var cands []proxyCandidate
	collectFromDataNode := func(dnID int64, isPG bool) {
		if dnID <= 0 {
			return
		}
		ex, ok := st.nodeExtras[dnID]
		if !ok || len(ex.ManagedMembers) == 0 {
			return
		}
		for _, m := range ex.ManagedMembers {
			uid := strings.TrimSpace(m.AgentNodeUid)
			if uid == "" {
				continue
			}
			cands = append(cands, proxyCandidate{
				nodeUID: uid,
				host:    strings.TrimSpace(m.Host),
				isPG:    isPG,
				writer:  strings.EqualFold(m.Role, "writer") || strings.EqualFold(m.Role, "master") || strings.EqualFold(m.Role, "primary"),
			})
		}
	}

	hasPG := appRec.EnablePostgres && (appRec.PgNodeId > 0 || strings.TrimSpace(appRec.PgDsnCipher) != "")
	if hasPG && appRec.PgNodeId > 0 {
		collectFromDataNode(appRec.PgNodeId, true)
	}
	redisNodeID := appRec.RedisNodeId
	if redisNodeID <= 0 {
		redisNodeID = st.defaultRedis
	}
	if redisNodeID > 0 {
		collectFromDataNode(redisNodeID, false)
	}

	// 若应用具备 PG 或 Redis 数据能力，追加应用主算力节点作为最低优先级兜底候选：
	// 当托管数据成员端口暂不可用或连接外部非托管数据库时，仍可由算力节点本地 Agent 代理协议转发，杜绝漏注 DATABASE_URL。
	if assignedUID := strings.TrimSpace(st.nodeUIDByID[appRec.AssignedNodeId]); assignedUID != "" {
		if hasPG {
			cands = append(cands, proxyCandidate{nodeUID: assignedUID, isPG: true, fallback: true})
		}
		if redisNodeID > 0 {
			cands = append(cands, proxyCandidate{nodeUID: assignedUID, isPG: false, fallback: true})
		}
	}
	return cands
}

func (c *Coordinator) resolveCandidateHost(cd proxyCandidate, meta tunnel.AgentRuntimeMeta) string {
	if h := strings.TrimSpace(meta.DataProxyHost); h != "" {
		return h
	}
	if cd.host != "" {
		return cd.host
	}
	if explicitURL := strings.TrimSpace(meta.DataProxyURL); explicitURL != "" {
		if u, err := url.Parse(explicitURL); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
	}
	return pickReachableHostIP(c.hub.HostIPs(cd.nodeUID))
}

func (c *Coordinator) resolveEndpointsForApp(appRec *entity.Apps, st *topologyState) AppDataEndpoints {
	var out AppDataEndpoints
	if appRec == nil || st == nil || c.hub == nil {
		return out
	}
	cands := c.collectCandidatesForApp(appRec, st)
	if len(cands) == 0 {
		return out
	}
	assignedUID := st.nodeUIDByID[appRec.AssignedNodeId]

	// 1. HTTP 数据代理（:18081）
	out.HTTPNodeUID, out.HTTPBaseURL = c.pickHTTPProxy(assignedUID, cands)

	// 2. PG 原生线协议代理（:15432）：仅当应用开启 PG 时解析，优先选托管 PG 成员节点（同机 -> writer -> 其他 PG 成员 -> 其他托管成员 -> 兜底应用所在算力节点）
	if appRec.EnablePostgres && (appRec.PgNodeId > 0 || strings.TrimSpace(appRec.PgDsnCipher) != "") {
		out.PGNodeUID, out.PGHost, out.PGPort = c.pickWireProxy(assignedUID, cands, true)
	}

	// 3. Redis 原生 RESP 协议代理（:16379）：优先选托管 Redis 成员节点（同机 -> master -> 其他 Redis 成员 -> 回落 HTTP 代理节点）
	redisNodeID := appRec.RedisNodeId
	if redisNodeID <= 0 {
		redisNodeID = st.defaultRedis
	}
	if redisNodeID > 0 {
		out.RedisNodeUID, out.RedisHost, out.RedisPort = c.pickWireProxy(assignedUID, cands, false)
	}
	return out
}

func (c *Coordinator) pickHTTPProxy(assignedUID string, cands []proxyCandidate) (string, string) {
	resolveOnlineURL := func(cd proxyCandidate) string {
		if !c.hub.IsOnline(cd.nodeUID) {
			return ""
		}
		meta, ok := c.hub.AgentMeta(cd.nodeUID)
		if !ok || meta.DataProxyPort <= 0 {
			return ""
		}
		if explicit := strings.TrimRight(strings.TrimSpace(meta.DataProxyURL), "/"); explicit != "" {
			return explicit
		}
		host := c.resolveCandidateHost(cd, meta)
		if host == "" {
			return ""
		}
		return "http://" + net.JoinHostPort(host, strconv.Itoa(meta.DataProxyPort))
	}

	if assignedUID != "" {
		for _, cd := range cands {
			if !cd.fallback && cd.nodeUID == assignedUID {
				if u := resolveOnlineURL(cd); u != "" {
					return cd.nodeUID, u
				}
			}
		}
	}
	for _, cd := range cands {
		if !cd.fallback && cd.isPG && cd.writer {
			if u := resolveOnlineURL(cd); u != "" {
				return cd.nodeUID, u
			}
		}
	}
	for _, cd := range cands {
		if !cd.fallback && cd.isPG {
			if u := resolveOnlineURL(cd); u != "" {
				return cd.nodeUID, u
			}
		}
	}
	for _, cd := range cands {
		if !cd.fallback && !cd.isPG && cd.writer {
			if u := resolveOnlineURL(cd); u != "" {
				return cd.nodeUID, u
			}
		}
	}
	for _, cd := range cands {
		if !cd.fallback && !cd.isPG {
			if u := resolveOnlineURL(cd); u != "" {
				return cd.nodeUID, u
			}
		}
	}
	for _, cd := range cands {
		if cd.fallback {
			if u := resolveOnlineURL(cd); u != "" {
				return cd.nodeUID, u
			}
		}
	}
	return "", ""
}

func (c *Coordinator) pickWireProxy(assignedUID string, cands []proxyCandidate, forPG bool) (string, string, int) {
	resolveWire := func(cd proxyCandidate) (string, int) {
		if !c.hub.IsOnline(cd.nodeUID) {
			return "", 0
		}
		meta, ok := c.hub.AgentMeta(cd.nodeUID)
		if !ok {
			return "", 0
		}
		port := meta.RedisProxyPort
		if forPG {
			port = meta.PGProxyPort
		}
		if port <= 0 {
			return "", 0
		}
		host := c.resolveCandidateHost(cd, meta)
		if host == "" {
			return "", 0
		}
		return host, port
	}

	// 1. 同机房/同机且匹配目标引擎的托管成员优先
	if assignedUID != "" {
		for _, cd := range cands {
			if !cd.fallback && cd.isPG == forPG && cd.nodeUID == assignedUID {
				if h, p := resolveWire(cd); h != "" && p > 0 {
					return cd.nodeUID, h, p
				}
			}
		}
	}
	// 2. 目标引擎 writer/master 托管成员优先
	for _, cd := range cands {
		if !cd.fallback && cd.isPG == forPG && cd.writer {
			if h, p := resolveWire(cd); h != "" && p > 0 {
				return cd.nodeUID, h, p
			}
		}
	}
	// 3. 目标引擎其他在线托管成员
	for _, cd := range cands {
		if !cd.fallback && cd.isPG == forPG {
			if h, p := resolveWire(cd); h != "" && p > 0 {
				return cd.nodeUID, h, p
			}
		}
	}
	// 4. 若该引擎节点为外部非托管库，但应用另一数据引擎托管在在线 Agent 上，也可由该就近 Agent 代为协议转发
	if assignedUID != "" {
		for _, cd := range cands {
			if !cd.fallback && cd.nodeUID == assignedUID {
				if h, p := resolveWire(cd); h != "" && p > 0 {
					return cd.nodeUID, h, p
				}
			}
		}
	}
	for _, cd := range cands {
		if !cd.fallback {
			if h, p := resolveWire(cd); h != "" && p > 0 {
				return cd.nodeUID, h, p
			}
		}
	}
	// 5. 最低优先级兜底：使用应用主算力节点自身在线 Agent 代理转发（避免全部托管数据节点短暂不可用或外置库时漏注 DATABASE_URL）
	for _, cd := range cands {
		if cd.fallback && cd.isPG == forPG {
			if h, p := resolveWire(cd); h != "" && p > 0 {
				return cd.nodeUID, h, p
			}
		}
	}
	return "", "", 0
}

func (c *Coordinator) buildAppEntry(ctx context.Context, a *entity.Apps, st *topologyState) *tunnel.DataProxyAppEntry {
	entry := &tunnel.DataProxyAppEntry{
		AppID:          a.Id,
		WorkspaceID:    a.WorkspaceId,
		DataTokenHash:  strings.ToLower(strings.TrimSpace(a.DataTokenHash)),
		EnablePostgres: a.EnablePostgres,
		PgSchemaName:   strings.TrimSpace(a.PgSchemaName),
		DataFrozen:     migrationguard.IsAppDataFrozen(ctx, a.Id),
	}

	// 解析 PG 低权限应用专属写/读连接串与代理用户名
	if a.EnablePostgres && strings.TrimSpace(a.PgDsnCipher) != "" {
		entry.PgProxyUser = pgschema.RoleNameForApp(a.WorkspaceId, a.Id)
		if plainWrite, err := crypto.DecryptSecret(a.PgDsnCipher); err == nil && strings.TrimSpace(plainWrite) != "" {
			entry.PgWriteDSN = strings.TrimSpace(plainWrite)
			if dn := st.dataNodesByID[a.PgNodeId]; dn != nil && strings.TrimSpace(dn.ReadDsnCipher) != "" {
				if plainReadAdmin, rErr := crypto.DecryptSecret(dn.ReadDsnCipher); rErr == nil && strings.TrimSpace(plainReadAdmin) != "" {
					if tenantRead, rwErr := pgschema.RewriteTenantReadDSN(entry.PgWriteDSN, plainReadAdmin); rwErr == nil {
						entry.PgReadDSN = tenantRead
					}
				}
			}
		}
	}

	// 解析 Redis 连接串（绑定节点优先，未显式绑定则走默认 Redis 节点）
	redisNodeID := a.RedisNodeId
	if redisNodeID <= 0 {
		redisNodeID = st.defaultRedis
	}
	if dn := st.dataNodesByID[redisNodeID]; dn != nil && strings.TrimSpace(dn.DsnCipher) != "" {
		if plainRedis, err := crypto.DecryptSecret(dn.DsnCipher); err == nil && strings.TrimSpace(plainRedis) != "" {
			entry.RedisMode = dn.Mode
			entry.RedisDSN = strings.TrimSpace(plainRedis)
			entry.RedisMaster = strings.TrimSpace(st.nodeExtras[dn.Id].MasterName)
		}
	}

	// 没有任何本地 PG/Redis 可代理时不下发冗余项
	if entry.PgWriteDSN == "" && entry.RedisDSN == "" {
		return nil
	}

	// 核查账户欠费/冻结/数据配额耗尽态，下发给 Agent 实现内存级实时拦截与踢断
	if ownerID := st.wsOwnerByID[a.WorkspaceId]; ownerID > 0 {
		if reason := billing.DefaultMeter().CheckAllowed(ctx, ownerID, a.Id, billing.CheckKindDataWrite); reason != nil {
			entry.BlockedStatus = reason.HTTPStatus
			entry.BlockedMessage = reason.Message
		}
	}
	return entry
}

func pickReachableHostIP(ips []string) string {
	for _, raw := range ips {
		ip := net.ParseIP(strings.TrimSpace(raw))
		if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.To4() == nil {
			continue
		}
		return ip.String()
	}
	return ""
}

func resolveHubPublicBaseURL() string {
	for _, k := range []string{"FNDECK_HUB_PUBLIC_URL", "FNDECK_PUBLIC_BASE_URL"} {
		if v := strings.TrimRight(strings.TrimSpace(os.Getenv(k)), "/"); v != "" {
			return v
		}
	}
	return ""
}

func hashSnapshot(snap tunnel.DataProxySnapshot) string {
	raw, err := json.Marshal(snap)
	if err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
