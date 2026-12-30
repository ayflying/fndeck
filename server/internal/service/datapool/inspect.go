package datapool

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/os/gtime"
	"github.com/redis/go-redis/v9"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/bizctx"
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/errfmt"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// redisCPUSample 记录上次采样 Redis 进程累计 CPU 时间，用于计算实时进程 CPU 使用率。
type redisCPUSample struct {
	cpuSec   float64
	sampleAt time.Time
}

var (
	redisCPUMu      sync.Mutex
	redisCPUSamples = make(map[string]redisCPUSample)
)

type hostMetricRef struct {
	NodeName   string
	CpuPercent float64
	MemPercent float64
}

// extractMemberSummaries 从已加密保存的连接串快速提取静态成员摘要（不发网络探测，供列表页树形结构秒开）。
func extractMemberSummaries(n *entity.DataNodes, plainDSN, readDSN string) []v1.DataNodeMemberSummary {
	if n == nil {
		return []v1.DataNodeMemberSummary{}
	}
	if n.EngineType == consts.DataEnginePG {
		res := make([]v1.DataNodeMemberSummary, 0, 2)
		if addr := extractSingleHostPort(plainDSN, 5432); addr != "" {
			res = append(res, v1.DataNodeMemberSummary{
				Addr:      addr,
				Role:      "writer",
				RoleLabel: "写入器主库",
				Removable: false,
			})
		}
		if addr := extractSingleHostPort(readDSN, 5432); addr != "" {
			res = append(res, v1.DataNodeMemberSummary{
				Addr:      addr,
				Role:      "reader",
				RoleLabel: "读取器从库",
				Removable: true,
			})
		}
		return res
	}

	opts, err := redisclient.ParseUniversalOptions(plainDSN, parseNodeExtra(n.ExtraJson).MasterName)
	if err != nil || len(opts.Addrs) == 0 {
		return []v1.DataNodeMemberSummary{}
	}
	res := make([]v1.DataNodeMemberSummary, 0, len(opts.Addrs))
	removable := len(opts.Addrs) > 1
	for _, addr := range opts.Addrs {
		role := "master"
		label := "单机实例"
		switch n.Mode {
		case consts.DataModeSentinel:
			role = "sentinel"
			label = "哨兵节点"
		case consts.DataModeCluster:
			role = "master"
			label = "集群成员"
		}
		res = append(res, v1.DataNodeMemberSummary{
			Addr:      addr,
			Role:      role,
			RoleLabel: label,
			Removable: removable,
		})
	}
	return res
}

// DetailNode 返回指定 PG / Redis 集群下每个真实成员的实时状态、CPU/内存/连接负载及绑定应用详情。
func (s *Service) DetailNode(ctx context.Context, req *v1.DetailNodeReq) (*v1.DetailNodeRes, error) {
	authUser, err := bizctx.MustAuthUser(ctx)
	if err != nil {
		return nil, err
	}
	if !authUser.IsSuperAdmin() {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "仅平台超级管理员可查看数据节点详情")
	}
	if !authUser.HasScope(consts.ScopeNodesRead) && !authUser.HasScope(consts.ScopeAppsRead) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前令牌缺少查看数据节点详情权限")
	}

	var target *entity.DataNodes
	if err = dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: req.Id}).Scan(&target); err != nil || target == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "数据节点不存在")
	}
	var pool *entity.DataPools
	if err = dao.DataPools.Ctx(ctx).Where(do.DataPools{Id: target.PoolId}).Scan(&pool); err != nil || pool == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "归属数据池不存在")
	}
	if !CanAccessDataPool(authUser, pool, 0) && !authUser.IsSuperAdmin() {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "当前账号无权查看该数据节点详情")
	}

	plainDSN, err := crypto.DecryptSecret(target.DsnCipher)
	if err != nil {
		return nil, gerror.Wrap(err, "解密数据节点连接串失败")
	}
	readDSN := ""
	if strings.TrimSpace(target.ReadDsnCipher) != "" {
		readDSN, _ = crypto.DecryptSecret(target.ReadDsnCipher)
	}

	hostIdx := loadHostMetricsIndex(ctx)
	boundApps := loadBoundAppsForDataNode(ctx, target)

	var members []v1.DataNodeMemberDetail
	var schemaSizes map[string]int64
	if target.EngineType == consts.DataEnginePG {
		members, schemaSizes = inspectPGMembers(ctx, strings.TrimSpace(plainDSN), strings.TrimSpace(readDSN), hostIdx)
		for i := range boundApps {
			if sz, ok := schemaSizes[boundApps[i].PgSchemaName]; ok {
				boundApps[i].SchemaSizeBytes = sz
			}
		}
	} else {
		extra := parseNodeExtra(target.ExtraJson)
		members = inspectRedisMembers(ctx, target.Mode, strings.TrimSpace(plainDSN), extra.MasterName, hostIdx)
	}

	extra := parseNodeExtra(target.ExtraJson)
	for i := range members {
		if mm := findManagedMember(extra.ManagedMembers, members[i].Addr); mm != nil {
			members[i].Managed = true
			members[i].AgentNodeUid = mm.AgentNodeUid
			members[i].AgentNodeName = mm.AgentNodeName
			if members[i].Role == "sentinel" && mm.SentinelContainer != "" {
				members[i].ContainerName = mm.SentinelContainer
			} else {
				members[i].ContainerName = mm.ContainerName
			}
		}
	}
	// 将已先保存托管元数据、但仍在后台初始化/拉取快照尚未并入连接串的成员也补入详情列表，便于观测与一键清理
	members = appendPendingManagedMemberDetails(target, members, extra.ManagedMembers)

	// 顺带将实时探测到的数据库真实版本同步落库至 extra_json，确保列表页与详情页版本号始终一致
	if syncExtraVersionsFromDetails(&extra, members) {
		if rawExtra, mErr := json.Marshal(extra); mErr == nil {
			target.ExtraJson = string(rawExtra)
			_ = saveNodeExtra(ctx, target.Id, extra)
		}
	}
	// 若实时探测已确认主实例/集群健康在线，但数据库仍残留旧的 offline/provisioning 或 last_error，
	// 自动自愈写回 online，避免控制台出现「父行离线、展开子实例在线」的状态矛盾。
	reconcileNodeHealthFromDetail(ctx, target, &extra, members)

	return &v1.DetailNodeRes{
		Node:      toDataNodeItem(target, pool.Slug, len(boundApps)),
		Members:   members,
		BoundApps: boundApps,
	}, nil
}

// RemoveMember 从已有 PG 主从或 Redis 哨兵/分片集群中单独移除指定成员（保留主库与其余成员）。
func (s *Service) RemoveMember(ctx context.Context, req *v1.RemoveMemberReq) (*v1.RemoveMemberRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	targetAddr := strings.TrimSpace(req.Addr)
	if targetAddr == "" {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "待移除成员地址不能为空")
	}
	target, pool, plainDSN, err := loadNodeForExpansion(ctx, req.Id)
	if err != nil {
		return nil, err
	}

	extra := parseNodeExtra(target.ExtraJson)
	var msg string
	// 判断是否属于「已先保存托管元数据、仍在后台同步尚未并入连接串」的待并入成员：
	// 此类成员直接跳过主连接串摘除，交由下方托管容器清理逻辑彻底删除容器与数据卷，避免残留孤儿容器。
	isPendingManaged := isPendingManagedMember(target, plainDSN, targetAddr, extra.ManagedMembers)
	if isPendingManaged {
		msg = fmt.Sprintf("已取消待并入成员 %s", targetAddr)
	} else {
		switch target.EngineType {
		case consts.DataEnginePG:
			msg, err = removePGReplicaMember(ctx, target, targetAddr, req.Role)
		case consts.DataEngineRedis:
			msg, err = removeRedisClusterOrSentinelMember(ctx, target, plainDSN, targetAddr)
		default:
			return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "不支持的数据引擎类型")
		}
		if err != nil {
			return nil, err
		}
	}

	// 若该成员在托管列表中，默认同步彻底删除对应算力节点上的容器（含哨兵容器）及数据卷，不留残留
	if len(extra.ManagedMembers) > 0 {
		kept := make([]v1.ManagedMemberMeta, 0, len(extra.ManagedMembers))
		removedManaged := false
		cleanedAny := false
		for _, m := range extra.ManagedMembers {
			match := strings.EqualFold(m.Addr, targetAddr) || strings.EqualFold(m.SentinelAddr, targetAddr) ||
				(target.EngineType == consts.DataEnginePG && m.Role == "reader")
			if match {
				removedManaged = true
				if !req.KeepContainer {
					cDone, _, rmErr := cleanupManagedMemberContainersSafely(ctx, target.Id, m, true)
					if rmErr != nil {
						return nil, gerror.Wrapf(rmErr, "清理算力节点「%s」上的托管容器 %s 失败（若宿主机已永久离线，可勾选「仅删平台记录」）",
							firstNonEmpty(m.AgentNodeName, m.AgentNodeUid), m.ContainerName)
					}
					if cDone {
						cleanedAny = true
					}
				}
				continue
			}
			kept = append(kept, m)
		}
		if removedManaged {
			extra.ManagedMembers = kept
			_ = saveNodeExtra(ctx, target.Id, extra)
			if cleanedAny {
				msg += "，并已同步彻底删除宿主机容器与数据卷"
			}
		}
	}

	InvalidateCache(target.Id)
	clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(target.Id, 10))

	var refreshed *entity.DataNodes
	_ = dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: target.Id}).Scan(&refreshed)
	pgBound, redisBound := countBoundAppsByDataNode(ctx)
	bound := pgBound[target.Id]
	if target.EngineType == consts.DataEngineRedis {
		bound = redisBound[target.Id]
	}

	audit.Record(ctx, "datanode.remove_member", "data_node", target.Name, map[string]any{
		"node_id":     target.Id,
		"engine_type": target.EngineType,
		"mode":        target.Mode,
		"member_addr": targetAddr,
	})
	return &v1.RemoveMemberRes{
		Ok:      true,
		Message: msg,
		Node:    toDataNodeItem(refreshed, pool.Slug, bound),
	}, nil
}

// appendPendingManagedMemberSummaries 将已先落盘托管元数据但尚未并入连接串的成员追加到列表树摘要中，
// 保证容器一旦在算力节点拉起就在控制台立即可见、可追踪、可一键删除清理。
func appendPendingManagedMemberSummaries(n *entity.DataNodes, members []v1.DataNodeMemberSummary, managed []v1.ManagedMemberMeta) []v1.DataNodeMemberSummary {
	if n == nil || len(managed) == 0 {
		return members
	}
	seen := make(map[string]bool, len(members))
	for _, m := range members {
		seen[strings.ToLower(strings.TrimSpace(m.Addr))] = true
	}
	for _, mm := range managed {
		addr := strings.TrimSpace(mm.Addr)
		sentAddr := strings.TrimSpace(mm.SentinelAddr)
		if (addr != "" && seen[strings.ToLower(addr)]) || (sentAddr != "" && seen[strings.ToLower(sentAddr)]) {
			continue
		}
		displayAddr := addr
		role := mm.Role
		label := "成员（初始化中）"
		if n.EngineType == consts.DataEnginePG {
			if role == "" {
				role = "reader"
			}
			label = "读取器从库（同步中）"
		} else if n.Mode == consts.DataModeSentinel {
			if sentAddr != "" {
				displayAddr = sentAddr
			}
			role = "sentinel"
			label = "哨兵节点（初始化中）"
		} else {
			if role == "" {
				role = "master"
			}
			label = "集群成员（初始化中）"
		}
		if displayAddr == "" {
			continue
		}
		seen[strings.ToLower(displayAddr)] = true
		members = append(members, v1.DataNodeMemberSummary{
			Addr:          displayAddr,
			Role:          role,
			RoleLabel:     label,
			Removable:     true,
			Managed:       true,
			AgentNodeName: mm.AgentNodeName,
		})
	}
	return members
}

// appendPendingManagedMemberDetails 将尚未并入主连接串的托管成员追加到详情页成员列表。
func appendPendingManagedMemberDetails(n *entity.DataNodes, members []v1.DataNodeMemberDetail, managed []v1.ManagedMemberMeta) []v1.DataNodeMemberDetail {
	if n == nil || len(managed) == 0 {
		return members
	}
	seen := make(map[string]bool, len(members))
	for _, m := range members {
		seen[strings.ToLower(strings.TrimSpace(m.Addr))] = true
	}
	for _, mm := range managed {
		addr := strings.TrimSpace(mm.Addr)
		sentAddr := strings.TrimSpace(mm.SentinelAddr)
		if (addr != "" && seen[strings.ToLower(addr)]) || (sentAddr != "" && seen[strings.ToLower(sentAddr)]) {
			continue
		}
		displayAddr := addr
		role := mm.Role
		label := "托管成员（初始化中）"
		errHint := "托管容器正在后台初始化，就绪后自动并入集群"
		if n.EngineType == consts.DataEnginePG {
			if role == "" {
				role = "reader"
			}
			label = "读取器从库（同步中）"
			errHint = "托管从库正在后台执行压缩全量同步，完成后自动并入开启读写分离"
		} else if n.Mode == consts.DataModeSentinel {
			if sentAddr != "" {
				displayAddr = sentAddr
			}
			role = "sentinel"
			label = "哨兵节点（初始化中）"
		} else {
			if role == "" {
				role = "master"
			}
			label = "集群成员（初始化中）"
		}
		if displayAddr == "" {
			continue
		}
		seen[strings.ToLower(displayAddr)] = true
		members = append(members, v1.DataNodeMemberDetail{
			Addr:          displayAddr,
			Role:          role,
			RoleLabel:     label,
			Status:        "offline",
			Removable:     true,
			Managed:       true,
			AgentNodeUid:  mm.AgentNodeUid,
			AgentNodeName: mm.AgentNodeName,
			ContainerName: mm.ContainerName,
			Error:         errHint,
		})
	}
	return members
}

// isPendingManagedMember 判断待移除地址是否属于“已落盘托管元数据但尚未并入连接串”的成员。
func isPendingManagedMember(n *entity.DataNodes, plainDSN, targetAddr string, managed []v1.ManagedMemberMeta) bool {
	if findManagedMember(managed, targetAddr) == nil {
		return false
	}
	if n.EngineType == consts.DataEnginePG {
		return strings.TrimSpace(n.ReadDsnCipher) == ""
	}
	opts, err := redisclient.ParseUniversalOptions(plainDSN, parseNodeExtra(n.ExtraJson).MasterName)
	if err != nil {
		return false
	}
	for _, a := range opts.Addrs {
		if strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(targetAddr)) {
			return false
		}
	}
	return true
}

func removePGReplicaMember(ctx context.Context, target *entity.DataNodes, targetAddr, role string) (string, error) {
	if strings.TrimSpace(target.ReadDsnCipher) == "" {
		return "", gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前 PostgreSQL 节点未配置只读从库")
	}
	readPlain, _ := crypto.DecryptSecret(target.ReadDsnCipher)
	readAddr := extractSingleHostPort(readPlain, 5432)
	if role == "writer" || (readAddr != "" && !strings.EqualFold(readAddr, targetAddr) && role != "reader") {
		return "", gerror.NewCode(gcode.CodeBusinessValidationFailed, "主库不可单独移除；如需删除整个节点请在集群行点击删除")
	}
	if _, err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: target.Id}).Data(do.DataNodes{
		ReadDsnCipher: "",
		Mode:          consts.DataModeStandalone,
		LastCheckAt:   gtime.Now(),
	}).Update(); err != nil {
		return "", gerror.Wrap(err, "清除只读从库配置失败")
	}
	return fmt.Sprintf("已移除 PostgreSQL 只读从库 %s，主库已切回单机模式", targetAddr), nil
}

func removeRedisClusterOrSentinelMember(ctx context.Context, target *entity.DataNodes, rawDSN, targetAddr string) (string, error) {
	if target.Mode == consts.DataModeStandalone {
		return "", gerror.NewCode(gcode.CodeBusinessValidationFailed, "单机模式 Redis 只有一个实例，如需删除请直接移除整个节点")
	}
	opts, err := redisclient.ParseUniversalOptions(rawDSN, parseNodeExtra(target.ExtraJson).MasterName)
	if err != nil {
		return "", err
	}

	// Cluster 模式移除前先检查槽位持有情况，防止误删在线且持槽的主分片；
	// 若目标已离线（fail）或无槽位，向全部在线节点广播 CLUSTER FORGET 彻底清理拓扑幽灵记录。
	forgotCount := 0
	foundInTopology := false
	var selfAliasOwner string
	var lastForgetErr error
	if target.Mode == consts.DataModeCluster {
		pCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		var targetClusterID string
		var onlineOthers []*redis.Client
		for _, addr := range opts.Addrs {
			if strings.EqualFold(addr, targetAddr) {
				continue
			}
			c := redis.NewClient(&redis.Options{Addr: addr, Username: opts.Username, Password: opts.Password})
			if rawNodes, nErr := c.ClusterNodes(pCtx).Result(); nErr == nil {
				onlineOthers = append(onlineOthers, c)
				for _, cn := range parseRedisClusterNodes(rawNodes) {
					if strings.EqualFold(cn.Addr, targetAddr) {
						foundInTopology = true
						// 若在线种子节点的 myself 自身广播地址正好是 targetAddr，说明该节点容器的 --cluster-announce-ip 写成了别的 IP
						if cn.IsSelf && !strings.EqualFold(addr, targetAddr) {
							selfAliasOwner = addr
						}
						if !cn.Failed && cn.Slots > 0 {
							for _, oc := range onlineOthers {
								_ = oc.Close()
							}
							return "", gerror.NewCodef(gcode.CodeBusinessValidationFailed,
								"成员 %s 当前在线且仍持有 %d 个哈希槽，直接移除会导致部分键不可读写；请先迁移其槽位后再移除",
								targetAddr, cn.Slots)
						}
						if targetClusterID == "" {
							targetClusterID = cn.ID
						}
						break
					}
				}
			} else {
				_ = c.Close()
			}
		}
		if selfAliasOwner != "" {
			for _, oc := range onlineOthers {
				_ = oc.Close()
			}
			ownerHost, _, _ := net.SplitHostPort(selfAliasOwner)
			return "", gerror.NewCodef(gcode.CodeBusinessValidationFailed,
				"成员 %s 实际是节点 %s 自身上报的 --cluster-announce-ip（与实际 IP 不一致导致的幽灵地址），Redis 不允许 FORGET 自身；请将 %s 容器的 --cluster-announce-ip 改为 %s 并重启",
				targetAddr, selfAliasOwner, selfAliasOwner, ownerHost)
		}
		if targetClusterID != "" {
			for _, oc := range onlineOthers {
				if fErr := oc.ClusterForget(pCtx, targetClusterID).Err(); fErr == nil {
					forgotCount++
				} else {
					lastForgetErr = fErr
				}
			}
		}
		for _, oc := range onlineOthers {
			_ = oc.Close()
		}
	}

	nextDSN, remain, removed := removeRedisMemberFromDSN(rawDSN, targetAddr)
	if !removed {
		// 该成员仅存在于 Redis Cluster 内部 nodes.conf 拓扑（如历史 announce-ip 残留的离线幽灵节点）
		if target.Mode == consts.DataModeCluster && (forgotCount > 0 || !foundInTopology) {
			if forgotCount > 0 {
				return fmt.Sprintf("已从 Redis Cluster 内部拓扑移除残留/离线成员 %s（已在 %d 个在线节点执行 CLUSTER FORGET）", targetAddr, forgotCount), nil
			}
			return fmt.Sprintf("成员 %s 已不在集群入口与拓扑中，刷新即可同步最新状态", targetAddr), nil
		}
		if lastForgetErr != nil {
			return "", gerror.Wrapf(lastForgetErr, "向 Redis 集群执行 CLUSTER FORGET 移除成员 %s 失败", targetAddr)
		}
		return "", gerror.NewCodef(gcode.CodeNotFound, "集群连接配置中未找到成员 %s（若为仅由拓扑发现的远端副本，请先停止对应容器）", targetAddr)
	}
	if remain == 0 {
		return "", gerror.NewCode(gcode.CodeBusinessValidationFailed, "不能移除集群最后一个入口成员；如需删除整个集群请直接删除该数据节点")
	}
	if err = saveExpandedRedisDSN(ctx, target.Id, nextDSN); err != nil {
		return "", err
	}
	if forgotCount > 0 {
		return fmt.Sprintf("已从 Redis 集群移除成员 %s（已在 %d 个节点执行 CLUSTER FORGET，剩余 %d 个入口）", targetAddr, forgotCount, remain), nil
	}
	return fmt.Sprintf("已从集群入口移除成员 %s（剩余 %d 个入口节点）", targetAddr, remain), nil
}

// removeRedisMemberFromDSN 从逗号分隔的 Redis 连接串中按 host:port 精确剔除目标成员。
func removeRedisMemberFromDSN(rawDSN, targetAddr string) (nextDSN string, remain int, removed bool) {
	normTarget := strings.ToLower(normalizeHostPort(targetAddr, 6379))
	parts := strings.Split(rawDSN, ",")
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		item := strings.TrimSpace(p)
		if item == "" {
			continue
		}
		addr := strings.ToLower(extractSingleHostPort(item, 6379))
		if addr == normTarget {
			removed = true
			continue
		}
		kept = append(kept, item)
	}
	return strings.Join(kept, ","), len(kept), removed
}

// ---------- PostgreSQL 实时成员探测 ----------

func inspectPGMembers(ctx context.Context, writeDSN, readDSN string, hostIdx map[string]hostMetricRef) ([]v1.DataNodeMemberDetail, map[string]int64) {
	type probeTask struct {
		dsn       string
		role      string
		roleLabel string
		removable bool
	}
	tasks := []probeTask{
		{dsn: writeDSN, role: "writer", roleLabel: "写入器主库", removable: false},
	}
	if readDSN != "" {
		tasks = append(tasks, probeTask{dsn: readDSN, role: "reader", roleLabel: "读取器从库", removable: true})
	}

	members := make([]v1.DataNodeMemberDetail, len(tasks))
	var schemaSizes map[string]int64
	var wg sync.WaitGroup
	var szMu sync.Mutex

	for i, tk := range tasks {
		wg.Add(1)
		go func(idx int, t probeTask) {
			defer wg.Done()
			detail, sizes := probeSinglePGMember(ctx, t.dsn, t.role, t.roleLabel, t.removable, hostIdx)
			members[idx] = detail
			if idx == 0 && len(sizes) > 0 {
				szMu.Lock()
				schemaSizes = sizes
				szMu.Unlock()
			}
		}(i, tk)
	}
	wg.Wait()
	return members, schemaSizes
}

func probeSinglePGMember(ctx context.Context, dsn, role, roleLabel string, removable bool, hostIdx map[string]hostMetricRef) (v1.DataNodeMemberDetail, map[string]int64) {
	addr := extractSingleHostPort(dsn, 5432)
	detail := newEmptyMemberDetail(addr, role, roleLabel, removable)
	attachHostMetrics(&detail, addr, hostIdx)

	started := time.Now()
	pCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	db, err := sql.Open("postgres", dsn)
	if err != nil {
		detail.Status = consts.NodeStatusOffline
		detail.Error = truncateStr(errfmt.Friendly(err), 200)
		return detail, nil
	}
	defer db.Close()

	var fullVer string
	var inRecovery bool
	var dbSize int64
	var uptimeSec int64
	if err = db.QueryRowContext(pCtx,
		`SELECT version(), pg_is_in_recovery(), pg_database_size(current_database()), COALESCE(EXTRACT(EPOCH FROM (now() - pg_postmaster_start_time()))::bigint, 0)`).
		Scan(&fullVer, &inRecovery, &dbSize, &uptimeSec); err != nil {
		detail.Status = consts.NodeStatusOffline
		detail.LatencyMs = time.Since(started).Milliseconds()
		detail.Error = truncateStr(errfmt.Friendly(err), 200)
		return detail, nil
	}

	detail.Status = consts.NodeStatusOnline
	detail.LatencyMs = time.Since(started).Milliseconds()
	detail.Version = shortenPGVersion(fullVer)
	detail.DbSizeBytes = dbSize
	detail.UptimeSec = uptimeSec

	var maxConnStr string
	if db.QueryRowContext(pCtx, `SHOW max_connections`).Scan(&maxConnStr) == nil {
		if n, convErr := strconv.ParseInt(strings.TrimSpace(maxConnStr), 10, 64); convErr == nil {
			detail.MaxConnections = n
		}
	}

	var totalConn, activeConn int64
	if db.QueryRowContext(pCtx,
		`SELECT count(*), count(*) FILTER (WHERE state = 'active') FROM pg_stat_activity WHERE datname = current_database()`).
		Scan(&totalConn, &activeConn) == nil {
		detail.Connections = totalConn
		detail.ActiveQueries = activeConn
	}

	var blksHit, blksRead int64
	if db.QueryRowContext(pCtx,
		`SELECT COALESCE(blks_hit,0), COALESCE(blks_read,0) FROM pg_stat_database WHERE datname = current_database()`).
		Scan(&blksHit, &blksRead) == nil && (blksHit+blksRead) > 0 {
		detail.HitRate = round1(float64(blksHit) * 100 / float64(blksHit+blksRead))
	}

	if inRecovery {
		var recvLSN, replayLSN string
		var lagSec int64
		if db.QueryRowContext(pCtx,
			`SELECT COALESCE(pg_last_wal_receive_lsn()::text,''), COALESCE(pg_last_wal_replay_lsn()::text,''), COALESCE(EXTRACT(EPOCH FROM (now() - pg_last_xact_replay_timestamp()))::bigint, 0)`).
			Scan(&recvLSN, &replayLSN, &lagSec) == nil {
			if recvLSN != "" && recvLSN == replayLSN {
				detail.ReplState = fmt.Sprintf("流复制同步中 · WAL %s（零延迟）", replayLSN)
			} else if replayLSN != "" {
				detail.ReplState = fmt.Sprintf("流复制中 · 回放 %s（延迟 %ds）", replayLSN, lagSec)
			} else {
				detail.ReplState = "只读恢复模式"
			}
			detail.ExtraStats["receive_lsn"] = recvLSN
			detail.ExtraStats["replay_lsn"] = replayLSN
		}
	} else {
		var replCount int
		if db.QueryRowContext(pCtx, `SELECT count(*) FROM pg_stat_replication`).Scan(&replCount) == nil {
			if replCount > 0 {
				detail.ReplState = fmt.Sprintf("主库运行中 · %d 台从库流复制在线", replCount)
			} else {
				detail.ReplState = "主库运行中（当前无流复制从库连接）"
			}
			detail.ExtraStats["streaming_replicas"] = strconv.Itoa(replCount)
		}
	}

	// 拉取前 15 条当前数据库会话活动，便于排障慢查询与锁等待
	rows, qErr := db.QueryContext(pCtx,
		`SELECT pid, COALESCE(usename,''), COALESCE(state,''), COALESCE(EXTRACT(EPOCH FROM (now() - query_start)) * 1000, 0)::bigint, COALESCE(query,'')
		 FROM pg_stat_activity
		 WHERE datname = current_database() AND pid <> pg_backend_pid()
		 ORDER BY (state = 'active') DESC, query_start ASC NULLS LAST
		 LIMIT 15`)
	if qErr == nil {
		defer rows.Close()
		for rows.Next() {
			var it v1.PGActivityItem
			if rows.Scan(&it.Pid, &it.Username, &it.State, &it.DurationMs, &it.Query) == nil {
				if it.DurationMs < 0 {
					it.DurationMs = 0
				}
				it.Query = truncateStr(strings.Join(strings.Fields(it.Query), " "), 180)
				detail.TopQueries = append(detail.TopQueries, it)
			}
		}
	}

	// 主库顺带汇总各 Schema 占用磁盘大小
	var sizes map[string]int64
	if !inRecovery {
		sRows, sErr := db.QueryContext(pCtx,
			`SELECT n.nspname, COALESCE(SUM(pg_total_relation_size(c.oid)), 0)::bigint
			 FROM pg_namespace n
			 LEFT JOIN pg_class c ON c.relnamespace = n.oid AND c.relkind IN ('r','m','p')
			 WHERE n.nspname NOT LIKE 'pg_%' AND n.nspname <> 'information_schema'
			 GROUP BY n.nspname`)
		if sErr == nil {
			defer sRows.Close()
			sizes = make(map[string]int64)
			for sRows.Next() {
				var name string
				var sz int64
				if sRows.Scan(&name, &sz) == nil {
					sizes[name] = sz
				}
			}
		}
	}

	return detail, sizes
}

// ---------- Redis 实时成员探测（单机 / 哨兵 / Cluster） ----------

type redisProbeTarget struct {
	addr      string
	role      string
	roleLabel string
	removable bool
	slots     string
	isSent    bool
}

func inspectRedisMembers(ctx context.Context, mode, rawDSN, masterName string, hostIdx map[string]hostMetricRef) []v1.DataNodeMemberDetail {
	opts, err := redisclient.ParseUniversalOptions(rawDSN, masterName)
	if err != nil || len(opts.Addrs) == 0 {
		return []v1.DataNodeMemberDetail{}
	}

	var targets []redisProbeTarget
	switch mode {
	case consts.DataModeCluster:
		targets = discoverRedisClusterTargets(ctx, opts)
	case consts.DataModeSentinel:
		targets = discoverRedisSentinelTargets(ctx, opts)
	default:
		for _, a := range opts.Addrs {
			targets = append(targets, redisProbeTarget{
				addr:      a,
				role:      "master",
				roleLabel: "单机实例",
				removable: false,
			})
		}
	}

	results := make([]v1.DataNodeMemberDetail, len(targets))
	var wg sync.WaitGroup
	for i, tk := range targets {
		wg.Add(1)
		go func(idx int, t redisProbeTarget) {
			defer wg.Done()
			results[idx] = probeSingleRedisMember(ctx, t, opts.Username, opts.Password, opts.MasterName, hostIdx)
		}(i, tk)
	}
	wg.Wait()
	return results
}

func discoverRedisClusterTargets(ctx context.Context, opts *redis.UniversalOptions) []redisProbeTarget {
	configSet := make(map[string]bool)
	for _, a := range opts.Addrs {
		configSet[strings.ToLower(a)] = true
	}

	// 尝试从首个在线种子节点读取 CLUSTER NODES 拿真实角色与槽位区间
	pCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	topoMap := make(map[string]clusterNodeSummary)
	slotRangeMap := make(map[string]string)
	for _, addr := range opts.Addrs {
		c := redis.NewClient(&redis.Options{Addr: addr, Username: opts.Username, Password: opts.Password})
		raw, err := c.ClusterNodes(pCtx).Result()
		_ = c.Close()
		if err == nil && strings.TrimSpace(raw) != "" {
			rawRanges := parseRedisClusterSlotRanges(raw)
			for _, cn := range parseRedisClusterNodes(raw) {
				addrKey := strings.ToLower(cn.Addr)
				// 若种子节点自身（myself）上报的 announce-ip 与实际接入地址不一致，归一化映射到接入地址，避免展示出幽灵假离线节点
				if cn.IsSelf && !strings.EqualFold(cn.Addr, addr) {
					seedKey := strings.ToLower(addr)
					cn.Addr = addr
					topoMap[seedKey] = cn
					if rng, ok := rawRanges[addrKey]; ok {
						slotRangeMap[seedKey] = rng
					}
					continue
				}
				topoMap[addrKey] = cn
				if rng, ok := rawRanges[addrKey]; ok {
					slotRangeMap[addrKey] = rng
				}
			}
			break
		}
	}

	seen := make(map[string]bool)
	targets := make([]redisProbeTarget, 0, len(opts.Addrs)+len(topoMap))

	addTarget := func(addr string) {
		key := strings.ToLower(addr)
		if seen[key] {
			return
		}
		seen[key] = true
		role := "master"
		label := "主分片"
		slots := slotRangeMap[key]
		if cn, ok := topoMap[key]; ok {
			if !cn.IsMaster {
				role = "replica"
				label = "从副本"
			}
		}
		// 仅保留配置中至少 1 个入口时才可删除；不在配置串里的拓扑残留节点（如离线幽灵节点）始终允许通过 CLUSTER FORGET 移除
		canRemove := !configSet[key] || len(opts.Addrs) > 1
		targets = append(targets, redisProbeTarget{
			addr:      addr,
			role:      role,
			roleLabel: label,
			removable: canRemove,
			slots:     slots,
		})
	}

	for _, a := range opts.Addrs {
		addTarget(a)
	}
	for _, cn := range topoMap {
		addTarget(cn.Addr)
	}
	return targets
}

func discoverRedisSentinelTargets(ctx context.Context, opts *redis.UniversalOptions) []redisProbeTarget {
	masterName := strings.TrimSpace(opts.MasterName)
	if masterName == "" {
		masterName = "mymaster"
	}
	pCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	targets := make([]redisProbeTarget, 0, len(opts.Addrs)+2)
	// 从首个在线哨兵实时发现当前主库与从库
	for _, sAddr := range opts.Addrs {
		sc := redis.NewSentinelClient(&redis.Options{Addr: sAddr})
		mAddr, err := sc.GetMasterAddrByName(pCtx, masterName).Result()
		if err == nil && len(mAddr) == 2 {
			targets = append(targets, redisProbeTarget{
				addr:      net.JoinHostPort(mAddr[0], mAddr[1]),
				role:      "writer",
				roleLabel: "主节点",
				removable: false,
			})
			if reps, rErr := sc.Replicas(pCtx, masterName).Result(); rErr == nil {
				for _, r := range reps {
					if r["ip"] != "" && r["port"] != "" {
						targets = append(targets, redisProbeTarget{
							addr:      net.JoinHostPort(r["ip"], r["port"]),
							role:      "reader",
							roleLabel: "从节点",
							removable: false,
						})
					}
				}
			}
			_ = sc.Close()
			break
		}
		_ = sc.Close()
	}

	canRemoveSentinel := len(opts.Addrs) > 1
	for _, sAddr := range opts.Addrs {
		targets = append(targets, redisProbeTarget{
			addr:      sAddr,
			role:      "sentinel",
			roleLabel: "哨兵节点",
			removable: canRemoveSentinel,
			isSent:    true,
		})
	}
	return targets
}

func probeSingleRedisMember(ctx context.Context, t redisProbeTarget, username, password, masterName string, hostIdx map[string]hostMetricRef) v1.DataNodeMemberDetail {
	detail := newEmptyMemberDetail(t.addr, t.role, t.roleLabel, t.removable)
	detail.Slots = t.slots
	attachHostMetrics(&detail, t.addr, hostIdx)

	started := time.Now()
	pCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	if t.isSent {
		sc := redis.NewSentinelClient(&redis.Options{Addr: t.addr})
		defer sc.Close()
		if err := sc.Ping(pCtx).Err(); err != nil {
			detail.Status = consts.NodeStatusOffline
			detail.LatencyMs = time.Since(started).Milliseconds()
			detail.Error = truncateStr(errfmt.Friendly(err), 200)
			return detail
		}
		detail.Status = consts.NodeStatusOnline
		detail.LatencyMs = time.Since(started).Milliseconds()
		infoClient := redis.NewClient(&redis.Options{Addr: t.addr})
		infoRaw, iErr := infoClient.Info(pCtx, "server", "clients", "cpu").Result()
		_ = infoClient.Close()
		if iErr == nil {
			kv := parseRedisInfoKV(infoRaw)
			detail.Version = formatRedisServerVersion(kv, true)
			detail.Connections = parseInt64(kv["connected_clients"])
			detail.UptimeSec = parseInt64(kv["uptime_in_seconds"])
			if cpuPct := computeRedisProcessCPUPercent(t.addr, kv); cpuPct >= 0 {
				detail.CpuPercent = cpuPct
				detail.CpuSource = "redis_process"
			}
		}
		if masterName == "" {
			masterName = "mymaster"
		}
		if mAddr, mErr := sc.GetMasterAddrByName(pCtx, masterName).Result(); mErr == nil && len(mAddr) == 2 {
			detail.ReplState = fmt.Sprintf("监控主库 %s (%s:%s)", masterName, mAddr[0], mAddr[1])
		}
		return detail
	}

	rc := redis.NewClient(&redis.Options{
		Addr:     t.addr,
		Username: username,
		Password: password,
	})
	defer rc.Close()

	if err := rc.Ping(pCtx).Err(); err != nil {
		detail.Status = consts.NodeStatusOffline
		detail.LatencyMs = time.Since(started).Milliseconds()
		detail.Error = truncateStr(errfmt.Friendly(err), 200)
		return detail
	}
	detail.Status = consts.NodeStatusOnline
	detail.LatencyMs = time.Since(started).Milliseconds()

	infoRaw, err := rc.Info(pCtx, "server", "clients", "memory", "stats", "cpu", "replication", "persistence", "keyspace").Result()
	if err != nil {
		return detail
	}
	kv := parseRedisInfoKV(infoRaw)
	if ver := formatRedisServerVersion(kv, false); ver != "" {
		detail.Version = ver
	}
	detail.UptimeSec = parseInt64(kv["uptime_in_seconds"])
	detail.Connections = parseInt64(kv["connected_clients"])
	detail.MaxConnections = parseInt64(kv["maxclients"])
	detail.OpsPerSec = parseInt64(kv["instantaneous_ops_per_sec"])
	detail.MemoryUsedBytes = parseInt64(kv["used_memory"])
	detail.MemoryLimitBytes = parseInt64(kv["maxmemory"])
	if detail.MemoryLimitBytes > 0 {
		detail.MemoryPercent = round1(float64(detail.MemoryUsedBytes) * 100 / float64(detail.MemoryLimitBytes))
	}

	hits := parseInt64(kv["keyspace_hits"])
	misses := parseInt64(kv["keyspace_misses"])
	if hits+misses > 0 {
		detail.HitRate = round1(float64(hits) * 100 / float64(hits+misses))
	}
	detail.KeyCount = sumRedisKeyspaceKeys(kv)

	if cpuPct := computeRedisProcessCPUPercent(t.addr, kv); cpuPct >= 0 {
		detail.CpuPercent = cpuPct
		detail.CpuSource = "redis_process"
	}

	// 主从/集群状态摘要
	roleStr := kv["role"]
	if roleStr == "slave" {
		detail.ReplState = fmt.Sprintf("跟随 %s:%s（%s）", kv["master_host"], kv["master_port"], kv["master_link_status"])
	} else if roleStr == "master" {
		slaves := parseInt64(kv["connected_slaves"])
		if t.slots != "" {
			detail.ReplState = fmt.Sprintf("槽位 %s · %d 个从副本", t.slots, slaves)
		} else if slaves > 0 {
			detail.ReplState = fmt.Sprintf("主节点 · %d 个从副本同步中", slaves)
		} else {
			detail.ReplState = "主节点运行中"
		}
	}

	if v := kv["mem_fragmentation_ratio"]; v != "" {
		detail.ExtraStats["mem_fragmentation_ratio"] = v
	}
	if v := kv["aof_enabled"]; v != "" {
		detail.ExtraStats["aof_enabled"] = v
	}
	if v := kv["maxmemory_policy"]; v != "" {
		detail.ExtraStats["maxmemory_policy"] = v
	}
	if v := kv["used_cpu_sys"]; v != "" {
		detail.ExtraStats["used_cpu_sys_sec"] = v
	}
	if v := kv["used_cpu_user"]; v != "" {
		detail.ExtraStats["used_cpu_user_sec"] = v
	}
	return detail
}

// ---------- 宿主机算力指标匹配与绑定应用汇总 ----------

func loadHostMetricsIndex(ctx context.Context) map[string]hostMetricRef {
	idx := make(map[string]hostMetricRef)
	var nodes []*entity.Nodes
	if err := dao.Nodes.Ctx(ctx).Where(do.Nodes{Status: consts.NodeStatusOnline}).Scan(&nodes); err != nil {
		return idx
	}
	hub := tunnel.DefaultHub()
	for _, n := range nodes {
		if strings.TrimSpace(n.MetricsJson) == "" || n.MetricsJson == "{}" {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(n.MetricsJson), &m) != nil {
			continue
		}
		cpuPct, okCPU := toFloat64(m["cpu_percent"])
		memPct, okMem := toFloat64(m["mem_percent"])
		if !okCPU && !okMem {
			continue
		}
		if !okCPU {
			cpuPct = -1
		}
		if !okMem {
			memPct = -1
		}
		ref := hostMetricRef{
			NodeName:   n.Name,
			CpuPercent: round1(cpuPct),
			MemPercent: round1(memPct),
		}
		if ip := strings.TrimSpace(hub.ClientIP(n.NodeUid)); ip != "" {
			idx[strings.ToLower(ip)] = ref
		}
		if u, err := url.Parse(strings.TrimSpace(n.DirectIngressUrl)); err == nil && u.Hostname() != "" {
			idx[strings.ToLower(u.Hostname())] = ref
		}
		if name := strings.TrimSpace(n.Name); name != "" {
			idx[strings.ToLower(name)] = ref
		}
	}
	return idx
}

func attachHostMetrics(detail *v1.DataNodeMemberDetail, addr string, hostIdx map[string]hostMetricRef) {
	if len(hostIdx) == 0 || addr == "" {
		return
	}
	host := extractHostOnly(addr)
	if host == "" {
		return
	}
	ref, ok := hostIdx[strings.ToLower(host)]
	if !ok {
		return
	}
	detail.HostNodeName = ref.NodeName
	detail.HostCpuPercent = ref.CpuPercent
	detail.HostMemPercent = ref.MemPercent
	if detail.CpuPercent < 0 && ref.CpuPercent >= 0 {
		detail.CpuPercent = ref.CpuPercent
		detail.CpuSource = "host_agent"
	}
}

func loadBoundAppsForDataNode(ctx context.Context, target *entity.DataNodes) []v1.DataNodeBoundAppItem {
	var apps []*entity.Apps
	cond := do.Apps{PgNodeId: target.Id}
	if target.EngineType == consts.DataEngineRedis {
		cond = do.Apps{RedisNodeId: target.Id}
	}
	if err := dao.Apps.Ctx(ctx).Where(cond).OrderAsc(dao.Apps.Columns().Id).Scan(&apps); err != nil || len(apps) == 0 {
		return []v1.DataNodeBoundAppItem{}
	}
	wsIDs := make([]int64, 0, len(apps))
	wsSeen := make(map[int64]bool)
	for _, a := range apps {
		if !wsSeen[a.WorkspaceId] {
			wsSeen[a.WorkspaceId] = true
			wsIDs = append(wsIDs, a.WorkspaceId)
		}
	}
	wsSlugMap := make(map[int64]string)
	var wss []*entity.Workspaces
	if dao.Workspaces.Ctx(ctx).WhereIn(dao.Workspaces.Columns().Id, wsIDs).Scan(&wss) == nil {
		for _, w := range wss {
			wsSlugMap[w.Id] = w.Slug
		}
	}
	res := make([]v1.DataNodeBoundAppItem, 0, len(apps))
	for _, a := range apps {
		res = append(res, v1.DataNodeBoundAppItem{
			AppId:         a.Id,
			WorkspaceSlug: wsSlugMap[a.WorkspaceId],
			AppSlug:       a.Slug,
			PgSchemaName:  a.PgSchemaName,
		})
	}
	return res
}

// ---------- 解析与计算辅助函数 ----------

func newEmptyMemberDetail(addr, role, roleLabel string, removable bool) v1.DataNodeMemberDetail {
	return v1.DataNodeMemberDetail{
		Addr:           addr,
		Role:           role,
		RoleLabel:      roleLabel,
		Status:         consts.NodeStatusOffline,
		Removable:      removable,
		CpuPercent:     -1,
		HostCpuPercent: -1,
		HostMemPercent: -1,
		MemoryPercent:  -1,
		HitRate:        -1,
		ExtraStats:     make(map[string]string),
		TopQueries:     []v1.PGActivityItem{},
	}
}

// computeRedisProcessCPUPercent 通过两次采样的 used_cpu_sys + used_cpu_user 差值计算 Redis 进程实时 CPU%；
// 首次采样无历史点时以累计 CPU / 运行秒数给出平均进程 CPU%。
func computeRedisProcessCPUPercent(addr string, kv map[string]string) float64 {
	sysCPU, err1 := strconv.ParseFloat(kv["used_cpu_sys"], 64)
	userCPU, err2 := strconv.ParseFloat(kv["used_cpu_user"], 64)
	if err1 != nil && err2 != nil {
		return -1
	}
	total := sysCPU + userCPU
	now := time.Now()
	key := strings.ToLower(addr)

	redisCPUMu.Lock()
	prev, ok := redisCPUSamples[key]
	redisCPUSamples[key] = redisCPUSample{cpuSec: total, sampleAt: now}
	redisCPUMu.Unlock()

	if ok {
		wall := now.Sub(prev.sampleAt).Seconds()
		delta := total - prev.cpuSec
		if wall >= 0.5 && wall <= 300 && delta >= 0 {
			return round1((delta / wall) * 100)
		}
	}
	uptime := parseInt64(kv["uptime_in_seconds"])
	if uptime > 0 && total >= 0 {
		return round1((total / float64(uptime)) * 100)
	}
	return -1
}

func parseRedisInfoKV(raw string) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(raw, "\n") {
		l := strings.TrimSpace(line)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if idx := strings.Index(l, ":"); idx > 0 {
			out[strings.TrimSpace(l[:idx])] = strings.TrimSpace(l[idx+1:])
		}
	}
	return out
}

func sumRedisKeyspaceKeys(kv map[string]string) int64 {
	var total int64
	for k, v := range kv {
		if !strings.HasPrefix(k, "db") {
			continue
		}
		for _, part := range strings.Split(v, ",") {
			if strings.HasPrefix(part, "keys=") {
				total += parseInt64(strings.TrimPrefix(part, "keys="))
			}
		}
	}
	return total
}

func parseRedisClusterSlotRanges(raw string) map[string]string {
	res := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 9 {
			continue
		}
		addr := fields[1]
		if at := strings.Index(addr, "@"); at >= 0 {
			addr = addr[:at]
		}
		slots := make([]string, 0)
		for _, tok := range fields[8:] {
			if strings.HasPrefix(tok, "[") {
				continue
			}
			slots = append(slots, tok)
		}
		if len(slots) > 0 {
			res[strings.ToLower(addr)] = strings.Join(slots, ", ")
		}
	}
	return res
}

func extractSingleHostPort(raw string, defaultPort int) string {
	item := strings.TrimSpace(raw)
	if item == "" {
		return ""
	}
	if strings.Contains(item, "://") {
		if u, err := url.Parse(item); err == nil && u.Host != "" {
			return normalizeHostPort(u.Host, defaultPort)
		}
	}
	if idx := strings.LastIndex(item, "@"); idx >= 0 {
		item = item[idx+1:]
	}
	if slash := strings.Index(item, "/"); slash >= 0 {
		item = item[:slash]
	}
	return normalizeHostPort(item, defaultPort)
}

func normalizeHostPort(hp string, defaultPort int) string {
	hp = strings.TrimSpace(hp)
	if hp == "" {
		return ""
	}
	if _, _, err := net.SplitHostPort(hp); err == nil {
		return hp
	}
	return net.JoinHostPort(strings.Trim(hp, "[]"), strconv.Itoa(defaultPort))
}

func extractHostOnly(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return strings.Trim(addr, "[]")
}

func shortenPGVersion(full string) string {
	fields := strings.Fields(strings.TrimSpace(full))
	if len(fields) >= 2 {
		return fields[0] + " " + fields[1]
	}
	return truncateStr(full, 40)
}

// formatRedisServerVersion 从 Redis/Valkey 的 INFO server 字段格式化可读数据库版本号。
func formatRedisServerVersion(kv map[string]string, isSentinel bool) string {
	if len(kv) == 0 {
		return ""
	}
	if v := strings.TrimSpace(kv["valkey_version"]); v != "" {
		if isSentinel {
			return "Valkey Sentinel " + v
		}
		return "Valkey " + v
	}
	if v := strings.TrimSpace(kv["redis_version"]); v != "" {
		if isSentinel {
			return "Redis Sentinel " + v
		}
		return "Redis " + v
	}
	return ""
}

// syncExtraVersionsFromDetails 将实时详情探测到的成员版本号汇总更新到 extra_json 结构中，返回是否有变化。
func syncExtraVersionsFromDetails(extra *nodeExtra, members []v1.DataNodeMemberDetail) bool {
	if extra == nil || len(members) == 0 {
		return false
	}
	changed := false
	var primaryVer string
	if extra.MemberVersions == nil {
		extra.MemberVersions = make(map[string]string)
	}
	for _, m := range members {
		ver := strings.TrimSpace(m.Version)
		if ver == "" {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(m.Addr))
		if key != "" && extra.MemberVersions[key] != ver {
			extra.MemberVersions[key] = ver
			changed = true
		}
		// 主版本号优先采用非哨兵数据实例版本
		if primaryVer == "" && m.Role != "sentinel" {
			primaryVer = ver
		}
	}
	if primaryVer == "" {
		for _, m := range members {
			if ver := strings.TrimSpace(m.Version); ver != "" {
				primaryVer = strings.Replace(ver, " Sentinel", "", 1)
				break
			}
		}
	}
	if primaryVer != "" && extra.EngineVersion != primaryVer {
		extra.EngineVersion = primaryVer
		changed = true
	}
	return changed
}

func parseInt64(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

func toFloat64(v any) (float64, bool) {
	switch val := v.(type) {
	case float64:
		return val, true
	case int64:
		return float64(val), true
	case int:
		return float64(val), true
	case json.Number:
		f, err := val.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func round1(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return -1
	}
	return math.Round(v*10) / 10
}

func findManagedMember(list []v1.ManagedMemberMeta, addr string) *v1.ManagedMemberMeta {
	key := strings.ToLower(strings.TrimSpace(addr))
	if key == "" {
		return nil
	}
	for i := range list {
		if strings.EqualFold(list[i].Addr, key) || strings.EqualFold(list[i].SentinelAddr, key) {
			return &list[i]
		}
	}
	return nil
}
