package dataproxy

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
)

const (
	dataEnvRefreshCooldown = 15 * time.Second
	dataEnvRefreshMaxConc  = 2
)

// AppDataRefreshFunc 定义数据代理端点缺失或失效时的应用环境变量自愈回调，避免 dataproxy 与 service/app 循环依赖。
type AppDataRefreshFunc func(ctx context.Context, appID int64, reason string) error

// Summary 将当前解析到的三协议数据代理端点编码为紧凑摘要字符串，随 ReleaseSpec 下发并由 Agent 心跳回传。
// 即使所有代理端点暂为空，也会返回非空格式串 "pg=|rd=|http="，便于区分“明确漏注”与“旧版 Agent 未上报”。
func (e AppDataEndpoints) Summary() string {
	pg := ""
	if h := strings.TrimSpace(e.PGHost); h != "" && e.PGPort > 0 {
		pg = net.JoinHostPort(h, strconv.Itoa(e.PGPort))
	}
	rd := ""
	if h := strings.TrimSpace(e.RedisHost); h != "" && e.RedisPort > 0 {
		rd = net.JoinHostPort(h, strconv.Itoa(e.RedisPort))
	}
	httpURL := strings.TrimRight(strings.TrimSpace(e.HTTPBaseURL), "/")
	return fmt.Sprintf("pg=%s|rd=%s|http=%s", pg, rd, httpURL)
}

// ParseEndpointsSummary 将 Summary() 编码的摘要还原为 AppDataEndpoints。
func ParseEndpointsSummary(raw string) AppDataEndpoints {
	var out AppDataEndpoints
	for _, part := range strings.Split(strings.TrimSpace(raw), "|") {
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 {
			continue
		}
		k := strings.TrimSpace(kv[0])
		v := strings.TrimSpace(kv[1])
		if v == "" {
			continue
		}
		switch k {
		case "pg":
			if h, p := splitHostPortInt(v); h != "" && p > 0 {
				out.PGHost = h
				out.PGPort = p
			}
		case "rd":
			if h, p := splitHostPortInt(v); h != "" && p > 0 {
				out.RedisHost = h
				out.RedisPort = p
			}
		case "http":
			out.HTTPBaseURL = strings.TrimRight(v, "/")
		}
	}
	return out
}

func splitHostPortInt(addr string) (string, int) {
	h, pStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return "", 0
	}
	p, err := strconv.Atoi(pStr)
	if err != nil || p <= 0 || p > 65535 {
		return "", 0
	}
	return strings.TrimSpace(h), p
}

// SetAppRefreshHook 注册数据代理端点缺失/失效时的异步应用环境变量自愈刷新回调。
func (c *Coordinator) SetAppRefreshHook(fn AppDataRefreshFunc) {
	c.refreshMu.Lock()
	c.refreshHook = fn
	c.refreshMu.Unlock()
}

type liveProxySets struct {
	pg    map[string]bool
	redis map[string]bool
	http  map[string]bool
}

func (c *Coordinator) collectLiveProxySets(st *topologyState) liveProxySets {
	live := liveProxySets{
		pg:    make(map[string]bool),
		redis: make(map[string]bool),
		http:  make(map[string]bool),
	}
	if c.hub == nil || st == nil {
		return live
	}

	// 按节点汇总全部已知可达主机名/IP（含托管数据成员声明的 Host、Agent 自报 DataProxyHost/URL 与 HostIPs）
	hostsByUID := make(map[string]map[string]struct{})
	addHost := func(uid, host string) {
		uid = strings.TrimSpace(uid)
		host = strings.TrimSpace(host)
		if uid == "" || host == "" {
			return
		}
		if hostsByUID[uid] == nil {
			hostsByUID[uid] = make(map[string]struct{})
		}
		hostsByUID[uid][host] = struct{}{}
	}
	for _, ex := range st.nodeExtras {
		for _, m := range ex.ManagedMembers {
			addHost(m.AgentNodeUid, m.Host)
		}
	}
	uidSet := make(map[string]struct{})
	for _, uid := range st.nodeUIDByID {
		if strings.TrimSpace(uid) != "" {
			uidSet[uid] = struct{}{}
		}
	}
	for _, uid := range c.hub.OnlineLocalNodeUIDs() {
		uidSet[uid] = struct{}{}
	}

	for uid := range uidSet {
		if !c.hub.IsOnline(uid) {
			continue
		}
		meta, ok := c.hub.AgentMeta(uid)
		if !ok {
			continue
		}
		if h := strings.TrimSpace(meta.DataProxyHost); h != "" {
			addHost(uid, h)
		}
		if explicitURL := strings.TrimRight(strings.TrimSpace(meta.DataProxyURL), "/"); explicitURL != "" {
			if meta.DataProxyPort > 0 {
				live.http[explicitURL] = true
			}
			if u, err := url.Parse(explicitURL); err == nil && u.Hostname() != "" {
				addHost(uid, u.Hostname())
			}
		}
		for _, ip := range c.hub.HostIPs(uid) {
			addHost(uid, ip)
		}
		for host := range hostsByUID[uid] {
			if meta.PGProxyPort > 0 {
				live.pg[net.JoinHostPort(host, strconv.Itoa(meta.PGProxyPort))] = true
			}
			if meta.RedisProxyPort > 0 {
				live.redis[net.JoinHostPort(host, strconv.Itoa(meta.RedisProxyPort))] = true
			}
			if meta.DataProxyPort > 0 {
				live.http["http://"+net.JoinHostPort(host, strconv.Itoa(meta.DataProxyPort))] = true
			}
		}
	}
	return live
}

// evaluateDataEnvDrift 判断托管应用当前容器注入的数据代理端点是否缺失或已失效，需要自动自愈刷新。
// 设计原则：
//  1. 缺失必选代理（如开启 PG 却未注 DATABASE_URL，或 Redis 缺失）一旦恢复在线代理，无论运行还是休眠立即自愈；
//  2. 容器内已有代理地址已下线/端口顺延失效且存在新的可用代理时，立即平滑刷新；
//  3. 运行中副本若当前绑定的代理仍在线健康，不因新节点恢复而无谓重启打扰活跃连接；
//  4. 休眠态冷备壳（replicas=0）若任意协议端点非最优，静默重建冷备壳切回最优就近端点（零停机零打扰）。
func evaluateDataEnvDrift(
	appRec *entity.Apps,
	got AppDataEndpoints,
	want AppDataEndpoints,
	isRunning bool,
	live liveProxySets,
) (reason string, needRefresh bool) {
	if appRec == nil {
		return "", false
	}

	// 1. PG 线协议代理校验（DATABASE_URL / FNDECK_PG_*）
	if appRec.EnablePostgres && want.PGHost != "" && want.PGPort > 0 {
		if got.PGHost == "" || got.PGPort <= 0 {
			return "missing_pg_proxy_healed", true
		}
		gotAddr := net.JoinHostPort(got.PGHost, strconv.Itoa(got.PGPort))
		wantAddr := net.JoinHostPort(want.PGHost, strconv.Itoa(want.PGPort))
		if gotAddr != wantAddr && !live.pg[gotAddr] {
			return "stale_pg_proxy_replaced", true
		}
	}

	// 2. Redis 线协议代理校验（REDIS_URL / FNDECK_REDIS_*）
	if want.RedisHost != "" && want.RedisPort > 0 {
		if got.RedisHost == "" || got.RedisPort <= 0 {
			return "missing_redis_proxy_healed", true
		}
		gotAddr := net.JoinHostPort(got.RedisHost, strconv.Itoa(got.RedisPort))
		wantAddr := net.JoinHostPort(want.RedisHost, strconv.Itoa(want.RedisPort))
		if gotAddr != wantAddr && !live.redis[gotAddr] {
			return "stale_redis_proxy_replaced", true
		}
	}

	// 3. HTTP 数据代理校验（FNDECK_DATA_URL）
	wantHTTP := strings.TrimRight(strings.TrimSpace(want.HTTPBaseURL), "/")
	gotHTTP := strings.TrimRight(strings.TrimSpace(got.HTTPBaseURL), "/")
	if wantHTTP != "" && gotHTTP != "" && gotHTTP != wantHTTP && !live.http[gotHTTP] {
		return "stale_http_proxy_replaced", true
	}

	// 4. 休眠冷备壳静默优化：零副本运行且期望代理端点整体发生变化时，后台无感重建冷备壳切回就近最优代理
	if !isRunning && want.HasAnyProxy() && !got.Equal(want) {
		return "sleeping_shell_endpoint_optimized", true
	}
	return "", false
}

type pendingEnvRefresh struct {
	appID  int64
	reason string
}

// reconcileStaleAppEnvs 在最新数据代理快照下发完成后，巡检本集群活跃托管应用，
// 自动修复因滚动更新/端口顺延/临时断联窗口造成的缺失或过期 DATABASE_URL / REDIS_URL / FNDECK_DATA_URL。
func (c *Coordinator) reconcileStaleAppEnvs(ctx context.Context, st *topologyState) {
	if c.hub == nil || st == nil {
		return
	}
	c.refreshMu.Lock()
	hook := c.refreshHook
	c.refreshMu.Unlock()
	if hook == nil {
		return
	}

	live := c.collectLiveProxySets(st)
	now := time.Now()
	var tasks []pendingEnvRefresh

	for _, a := range st.apps {
		if a == nil || a.ActiveReleaseId <= 0 || strings.TrimSpace(a.DataTokenHash) == "" {
			continue
		}
		if migrationguard.IsAppMigratingStatus(a.Status) {
			continue
		}
		wantEP := c.resolveEndpointsForApp(a, st)
		if !wantEP.HasAnyProxy() {
			continue
		}

		// 收集该应用实际部署到的所有节点（兼容多节点部署与单节点主绑定）
		nodeIDs := st.appNodeIDs[a.Id]
		if len(nodeIDs) == 0 && a.AssignedNodeId > 0 {
			nodeIDs = []int64{a.AssignedNodeId}
		}
		if len(nodeIDs) == 0 {
			continue
		}

		replicas, known := c.hub.LookupAppReplicas(a.Id)
		isRunning := (known && replicas > 0) || (!known && a.Status == consts.AppStatusRunning)

		var triggerReason string
		for _, nid := range nodeIDs {
			uid := st.nodeUIDByID[nid]
			if uid == "" || !c.hub.IsOnline(uid) {
				continue
			}
			gotSummary, hosted := c.hub.AppDataEndpointsOnNode(uid, a.Id)
			if !hosted || gotSummary == "" {
				continue
			}
			gotEP := ParseEndpointsSummary(gotSummary)
			if r, need := evaluateDataEnvDrift(a, gotEP, wantEP, isRunning, live); need {
				triggerReason = r
				break
			}
		}
		if triggerReason == "" {
			continue
		}

		// 按应用冷却防抖，防止目标节点异常时高频循环重试
		c.refreshMu.Lock()
		if c.refreshInFlight[a.Id] || (!c.lastRefreshAt[a.Id].IsZero() && now.Sub(c.lastRefreshAt[a.Id]) < dataEnvRefreshCooldown) {
			c.refreshMu.Unlock()
			continue
		}
		c.refreshInFlight[a.Id] = true
		c.lastRefreshAt[a.Id] = now
		c.refreshMu.Unlock()

		tasks = append(tasks, pendingEnvRefresh{appID: a.Id, reason: triggerReason})
	}
	if len(tasks) == 0 {
		return
	}

	go func(items []pendingEnvRefresh) {
		sem := make(chan struct{}, dataEnvRefreshMaxConc)
		var wg sync.WaitGroup
		for _, item := range items {
			it := item
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				defer func() {
					c.refreshMu.Lock()
					delete(c.refreshInFlight, it.appID)
					c.refreshMu.Unlock()
				}()

				refCtx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
				defer cancel()
				if err := hook(refCtx, it.appID, it.reason); err != nil {
					g.Log().Warningf(refCtx, "数据代理端点自动自愈刷新应用(id=%d, reason=%s)失败: %v", it.appID, it.reason, err)
				}
			}()
		}
		wg.Wait()
	}(tasks)
}
