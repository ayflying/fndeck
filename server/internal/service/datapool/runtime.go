// Package datapool 管理平台级的 PG / Redis 数据资源池与数据节点实例，
// 实现 Hub 控制面主库与用户应用业务数据层的彻底物理隔离，并支持多副本集群热缓存失效。
package datapool

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

type nodeExtra struct {
	MasterName     string                    `json:"master_name,omitempty"`
	EngineVersion  string                    `json:"engine_version,omitempty"`
	MemberVersions map[string]string         `json:"member_versions,omitempty"`
	ManagedMembers []v1.ManagedMemberMeta    `json:"managed_members,omitempty"`
	ProvisionTask  *v1.DataNodeProvisionTask `json:"provision_task,omitempty"`
}

type cachedAppRedisEntry struct {
	redisNodeID int64
	expiresAt   time.Time
}

type cachedPGNodeDSN struct {
	writeDSN  string
	readDSN   string
	expiresAt time.Time
}

var (
	rtMu            sync.RWMutex
	redisNodePools  = make(map[int64]redis.UniversalClient)
	appRedisCache   = make(map[int64]cachedAppRedisEntry)
	pgNodeDSNCache  = make(map[int64]cachedPGNodeDSN)
	defaultRedisMu  sync.RWMutex
	defaultRedisID  int64
	defaultRedisExp time.Time
)

// MaskEndpointPreview 从 PG 或 Redis 连接串中提取脱敏主机摘要（绝不包含账号或密码明文）。
func MaskEndpointPreview(engineType, rawDSN string) string {
	raw := strings.TrimSpace(rawDSN)
	if raw == "" {
		return ""
	}
	parts := strings.Split(raw, ",")
	previews := make([]string, 0, len(parts))
	for _, p := range parts {
		item := strings.TrimSpace(p)
		if item == "" {
			continue
		}
		if strings.Contains(item, "://") {
			u, err := url.Parse(item)
			if err != nil || u.Host == "" {
				continue
			}
			entry := u.Host
			if path := strings.Trim(u.Path, "/"); path != "" {
				entry += "/" + path
			}
			previews = append(previews, entry)
		} else {
			// 纯 host:port 格式去掉可能存在的 @ 之前敏感段
			if idx := strings.LastIndex(item, "@"); idx >= 0 {
				item = item[idx+1:]
			}
			previews = append(previews, item)
		}
	}
	joined := strings.Join(previews, ", ")
	if len(joined) > 150 {
		joined = joined[:147] + "..."
	}
	if joined == "" {
		return engineType + "://***"
	}
	return joined
}

// ProbeConnection 真实探测 PG（含可选只读从库）或 Redis（单机/哨兵/集群）连通性与延迟。
func ProbeConnection(ctx context.Context, engineType, mode, dsn, readDsn, masterName string) (int64, string, error) {
	latency, msg, _, _, err := ProbeConnectionWithVersion(ctx, engineType, mode, dsn, readDsn, masterName)
	return latency, msg, err
}

// ProbeConnectionWithVersion 真实探测 PG / Redis 连通性、延迟，并顺带返回主版本及各成员版本号。
func ProbeConnectionWithVersion(ctx context.Context, engineType, mode, dsn, readDsn, masterName string) (int64, string, string, map[string]string, error) {
	started := time.Now()
	pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	memberVersions := make(map[string]string)

	switch engineType {
	case consts.DataEnginePG:
		if strings.TrimSpace(dsn) == "" {
			return 0, "", "", nil, gerror.NewCode(gcode.CodeValidationFailed, "PostgreSQL 主连接串不能为空")
		}
		primaryVer, err := probePGVersion(pCtx, dsn)
		if err != nil {
			return time.Since(started).Milliseconds(), "", "", nil, gerror.Wrap(err, "PostgreSQL 主库连通性检测失败")
		}
		if addr := strings.ToLower(extractSingleHostPort(dsn, 5432)); addr != "" && primaryVer != "" {
			memberVersions[addr] = primaryVer
		}
		msg := "PostgreSQL 主库连通性验证通过"
		if strings.TrimSpace(readDsn) != "" {
			readVer, rErr := probePGVersion(pCtx, readDsn)
			if rErr != nil {
				return time.Since(started).Milliseconds(), "", "", nil, gerror.Wrap(rErr, "PostgreSQL 只读副本连通性检测失败")
			}
			if addr := strings.ToLower(extractSingleHostPort(readDsn, 5432)); addr != "" && readVer != "" {
				memberVersions[addr] = readVer
			}
			msg = "PostgreSQL 主库与只读副本连通性均验证通过"
		}
		if primaryVer != "" {
			msg += "（" + primaryVer + "）"
		}
		return time.Since(started).Milliseconds(), msg, primaryVer, memberVersions, nil

	case consts.DataEngineRedis:
		opts, err := redisclient.ParseUniversalOptions(dsn, masterName)
		if err != nil {
			return 0, "", "", nil, gerror.NewCode(gcode.CodeValidationFailed, err.Error())
		}
		opts.PoolSize = 4
		rc := redis.NewUniversalClient(opts)
		defer rc.Close()
		if err = rc.Ping(pCtx).Err(); err != nil {
			if strings.Contains(strings.ToUpper(err.Error()), "CLUSTERDOWN") {
				return time.Since(started).Milliseconds(), "", "", nil, gerror.New("Redis Cluster 节点已连通但尚未完成 16384 槽位分配，请继续通过「+ 加成员」加入主节点以自动分槽")
			}
			return time.Since(started).Milliseconds(), "", "", nil, gerror.Wrap(err, "Redis 连通性探测失败")
		}
		var primaryVer string
		if infoRaw, iErr := rc.Info(pCtx, "server").Result(); iErr == nil {
			primaryVer = formatRedisServerVersion(parseRedisInfoKV(infoRaw), false)
		}
		label := "单机"
		if opts.MasterName != "" || mode == consts.DataModeSentinel {
			label = "哨兵"
			for _, addr := range opts.Addrs {
				sVer := probeRedisAddrVersion(pCtx, addr, "", "", opts.TLSConfig, true)
				if sVer != "" {
					memberVersions[strings.ToLower(addr)] = sVer
					if primaryVer == "" {
						primaryVer = strings.Replace(sVer, " Sentinel", "", 1)
					}
				}
			}
		} else if len(opts.Addrs) > 1 || mode == consts.DataModeCluster {
			// Cluster 模式下 PING 可能在 0 槽位时依然返回 PONG，必须核验 cluster_state 与已分配槽位数，防止将未分槽集群误判为可用
			probeClient := redis.NewClient(&redis.Options{
				Addr:      opts.Addrs[0],
				Username:  opts.Username,
				Password:  opts.Password,
				TLSConfig: opts.TLSConfig,
			})
			cInfo, cErr := probeClient.ClusterInfo(pCtx).Result()
			if primaryVer == "" {
				if infoRaw, iErr := probeClient.Info(pCtx, "server").Result(); iErr == nil {
					primaryVer = formatRedisServerVersion(parseRedisInfoKV(infoRaw), false)
				}
			}
			_ = probeClient.Close()
			if cErr != nil {
				return time.Since(started).Milliseconds(), "", "", nil, gerror.Wrap(cErr, "Redis Cluster 拓扑状态探测失败")
			}
			if !strings.Contains(cInfo, "cluster_state:ok") {
				return time.Since(started).Milliseconds(), "", "", nil, gerror.New("Redis Cluster 节点已连通但 cluster_state 非 ok（可能尚未完成 16384 槽位分配或部分分片离线）")
			}
			for _, addr := range opts.Addrs {
				if primaryVer != "" {
					memberVersions[strings.ToLower(addr)] = primaryVer
				}
			}
			label = fmt.Sprintf("集群(%d节点)", len(opts.Addrs))
		} else if len(opts.Addrs) == 1 && primaryVer != "" {
			memberVersions[strings.ToLower(opts.Addrs[0])] = primaryVer
		}
		msg := fmt.Sprintf("Redis %s连通性验证通过", label)
		if primaryVer != "" {
			msg += "（" + primaryVer + "）"
		}
		return time.Since(started).Milliseconds(), msg, primaryVer, memberVersions, nil

	default:
		return 0, "", "", nil, gerror.NewCode(gcode.CodeValidationFailed, "不支持的数据引擎类型")
	}
}

func probePGVersion(ctx context.Context, dsn string) (string, error) {
	db, err := sql.Open("postgres", strings.TrimSpace(dsn))
	if err != nil {
		return "", err
	}
	defer db.Close()
	var fullVer string
	if err = db.QueryRowContext(ctx, "SELECT version()").Scan(&fullVer); err != nil {
		return "", err
	}
	return shortenPGVersion(fullVer), nil
}

func probeRedisAddrVersion(ctx context.Context, addr, username, password string, tlsCfg any, isSentinel bool) string {
	_ = tlsCfg
	c := redis.NewClient(&redis.Options{
		Addr:     addr,
		Username: username,
		Password: password,
	})
	defer c.Close()
	infoRaw, err := c.Info(ctx, "server").Result()
	if err != nil {
		return ""
	}
	return formatRedisServerVersion(parseRedisInfoKV(infoRaw), isSentinel)
}

// probeNodeVersionQuick 对尚未缓存 engine_version 的在线数据节点执行短超时版本探测（用于列表首次展示自动回填）。
func probeNodeVersionQuick(ctx context.Context, n *entity.DataNodes) (string, map[string]string) {
	if n == nil {
		return "", nil
	}
	plainDSN, err := crypto.DecryptSecret(n.DsnCipher)
	if err != nil || strings.TrimSpace(plainDSN) == "" {
		return "", nil
	}
	readDSN := ""
	if strings.TrimSpace(n.ReadDsnCipher) != "" {
		readDSN, _ = crypto.DecryptSecret(n.ReadDsnCipher)
	}
	extra := parseNodeExtra(n.ExtraJson)
	pCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	_, _, ver, memberVers, pErr := ProbeConnectionWithVersion(pCtx, n.EngineType, n.Mode, plainDSN, readDSN, extra.MasterName)
	if pErr != nil {
		return "", nil
	}
	return ver, memberVers
}

// InvalidateCache 清理指定数据节点（<=0 时清理全部）的本地连接池与路由缓存。
func InvalidateCache(nodeID int64) {
	rtMu.Lock()
	if nodeID <= 0 {
		for k, c := range redisNodePools {
			_ = c.Close()
			delete(redisNodePools, k)
		}
		appRedisCache = make(map[int64]cachedAppRedisEntry)
		pgNodeDSNCache = make(map[int64]cachedPGNodeDSN)
	} else {
		if c, ok := redisNodePools[nodeID]; ok {
			_ = c.Close()
			delete(redisNodePools, nodeID)
		}
		delete(pgNodeDSNCache, nodeID)
		appRedisCache = make(map[int64]cachedAppRedisEntry)
	}
	rtMu.Unlock()

	defaultRedisMu.Lock()
	defaultRedisExp = time.Time{}
	defaultRedisMu.Unlock()
}

// InvalidateAppCache 精准清理单个应用的 Redis 数据节点路由缓存（用于应用销毁时释放残留缓存项）。
func InvalidateAppCache(appID int64) {
	if appID <= 0 {
		return
	}
	rtMu.Lock()
	delete(appRedisCache, appID)
	rtMu.Unlock()
}

// ResolvePGNodeDSNs 按数据节点 ID 读取并解密 PG 主库（与可选只读从库）管理连接串。
func ResolvePGNodeDSNs(ctx context.Context, nodeID int64) (writeDSN, readDSN string, ok bool) {
	if nodeID <= 0 {
		return "", "", false
	}
	now := time.Now()
	rtMu.RLock()
	if ent, exists := pgNodeDSNCache[nodeID]; exists && now.Before(ent.expiresAt) {
		rtMu.RUnlock()
		return ent.writeDSN, ent.readDSN, ent.writeDSN != ""
	}
	rtMu.RUnlock()

	var rec *entity.DataNodes
	if err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: nodeID, EngineType: consts.DataEnginePG}).Scan(&rec); err != nil || rec == nil {
		return "", "", false
	}
	wPlain, err := crypto.DecryptSecret(rec.DsnCipher)
	if err != nil || strings.TrimSpace(wPlain) == "" {
		return "", "", false
	}
	rPlain := ""
	if strings.TrimSpace(rec.ReadDsnCipher) != "" {
		if dec, decErr := crypto.DecryptSecret(rec.ReadDsnCipher); decErr == nil {
			rPlain = strings.TrimSpace(dec)
		}
	}
	rtMu.Lock()
	pgNodeDSNCache[nodeID] = cachedPGNodeDSN{
		writeDSN:  strings.TrimSpace(wPlain),
		readDSN:   rPlain,
		expiresAt: now.Add(30 * time.Second),
	}
	rtMu.Unlock()
	return strings.TrimSpace(wPlain), rPlain, true
}

// ResolveRedisClientByNodeID 返回指定 Redis 数据节点的共享客户端连接池。
func ResolveRedisClientByNodeID(ctx context.Context, nodeID int64) redis.UniversalClient {
	if nodeID <= 0 {
		return nil
	}
	rtMu.RLock()
	if c, ok := redisNodePools[nodeID]; ok {
		rtMu.RUnlock()
		return c
	}
	rtMu.RUnlock()

	var rec *entity.DataNodes
	if err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: nodeID, EngineType: consts.DataEngineRedis}).Scan(&rec); err != nil || rec == nil {
		return nil
	}
	plainDSN, err := crypto.DecryptSecret(rec.DsnCipher)
	if err != nil || strings.TrimSpace(plainDSN) == "" {
		return nil
	}
	extra := parseNodeExtra(rec.ExtraJson)
	opts, err := redisclient.ParseUniversalOptions(plainDSN, extra.MasterName)
	if err != nil {
		return nil
	}
	client := redis.NewUniversalClient(opts)

	rtMu.Lock()
	if existing, ok := redisNodePools[nodeID]; ok {
		rtMu.Unlock()
		_ = client.Close()
		return existing
	}
	redisNodePools[nodeID] = client
	rtMu.Unlock()
	return client
}

// ResolveRedisClientForApp 解析指定应用 KV 应使用的用户 Redis 客户端：
// 1. 优先使用应用显式绑定的 apps.redis_node_id；
// 2. 若未绑定（存量应用），优先路由至平台默认 Redis 数据池中的在线节点；
// 3. 若平台尚未配置任何 Redis 数据池，返回 nil（由 kv_store 兼容回落至系统 Redis / PG）。
func ResolveRedisClientForApp(ctx context.Context, appID int64) redis.UniversalClient {
	if appID <= 0 {
		return nil
	}
	now := time.Now()
	rtMu.RLock()
	ent, cached := appRedisCache[appID]
	rtMu.RUnlock()

	var nodeID int64
	if cached && now.Before(ent.expiresAt) {
		nodeID = ent.redisNodeID
	} else {
		var appRec *entity.Apps
		if err := dao.Apps.Ctx(ctx).
			Fields(dao.Apps.Columns().RedisNodeId).
			Where(do.Apps{Id: appID}).
			Scan(&appRec); err == nil && appRec != nil {
			nodeID = appRec.RedisNodeId
		}
		rtMu.Lock()
		if len(appRedisCache) > 4096 {
			appRedisCache = make(map[int64]cachedAppRedisEntry)
		}
		appRedisCache[appID] = cachedAppRedisEntry{
			redisNodeID: nodeID,
			expiresAt:   now.Add(5 * time.Second),
		}
		rtMu.Unlock()
	}

	if nodeID <= 0 {
		nodeID = resolveDefaultRedisNodeID(ctx)
	}
	if nodeID <= 0 {
		return nil
	}
	return ResolveRedisClientByNodeID(ctx, nodeID)
}

// ListAllRedisClients 返回所有在线 Redis 数据节点的共享客户端集合（供计费存储采样完整统计用户 KV 容量）。
func ListAllRedisClients(ctx context.Context) []redis.UniversalClient {
	var nodes []*entity.DataNodes
	if err := dao.DataNodes.Ctx(ctx).
		Where(do.DataNodes{EngineType: consts.DataEngineRedis, Status: consts.NodeStatusOnline}).
		Scan(&nodes); err != nil || len(nodes) == 0 {
		return nil
	}
	res := make([]redis.UniversalClient, 0, len(nodes))
	for _, n := range nodes {
		if rc := ResolveRedisClientByNodeID(ctx, n.Id); rc != nil {
			res = append(res, rc)
		}
	}
	return res
}

// ResolveDefaultRedisNodeID 返回平台默认 Redis 数据池中当前首个在线节点 ID（0 表示未配置）。
func ResolveDefaultRedisNodeID(ctx context.Context) int64 {
	return resolveDefaultRedisNodeID(ctx)
}

// ResolveRedisEndpointKey 返回指定 Redis 数据节点归一化后的连接目标摘要（仅用于跨实例比对，不含密码）。
func ResolveRedisEndpointKey(ctx context.Context, nodeID int64) string {
	if nodeID <= 0 {
		return ""
	}
	var rec *entity.DataNodes
	if err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: nodeID, EngineType: consts.DataEngineRedis}).Scan(&rec); err != nil || rec == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(rec.EndpointPreview))
}

func resolveDefaultRedisNodeID(ctx context.Context) int64 {
	now := time.Now()
	defaultRedisMu.RLock()
	if now.Before(defaultRedisExp) {
		id := defaultRedisID
		defaultRedisMu.RUnlock()
		return id
	}
	defaultRedisMu.RUnlock()

	var foundID int64
	var defPool *entity.DataPools
	if err := dao.DataPools.Ctx(ctx).
		Where(do.DataPools{EngineType: consts.DataEngineRedis, IsDefault: true}).
		Limit(1).
		Scan(&defPool); err == nil && defPool != nil {
		var node *entity.DataNodes
		if err = dao.DataNodes.Ctx(ctx).
			Where(do.DataNodes{PoolId: defPool.Id, Status: consts.NodeStatusOnline}).
			OrderAsc(dao.DataNodes.Columns().Id).
			Limit(1).
			Scan(&node); err == nil && node != nil {
			foundID = node.Id
		}
	}

	defaultRedisMu.Lock()
	defaultRedisID = foundID
	defaultRedisExp = now.Add(10 * time.Second)
	defaultRedisMu.Unlock()
	return foundID
}

func parseNodeExtra(raw string) nodeExtra {
	var e nodeExtra
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &e)
	}
	return e
}
