package datapool

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/redis/go-redis/v9"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

// SwitchRole 在线切换 Redis Cluster 指定成员的主分片/从副本角色（无需重启容器）。
// 安全边界：已持有槽位的主分片禁止直接转为从副本，避免丢失槽位数据；从副本转主分片使用 CLUSTER FAILOVER 安全接管。
func (s *Service) SwitchRole(ctx context.Context, req *v1.SwitchRoleReq) (*v1.SwitchRoleRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	target, pool, plainDSN, err := loadNodeForExpansion(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if target.EngineType != consts.DataEngineRedis || target.Mode != consts.DataModeCluster {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "仅 Redis 分片集群（cluster）模式支持在线主从角色切换")
	}

	opts, err := redisclient.ParseUniversalOptions(plainDSN, "")
	if err != nil {
		return nil, err
	}
	memberAddr := normalizeHostPort(req.Addr, 6379)
	pCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	mc := redis.NewClient(&redis.Options{
		Addr:     memberAddr,
		Username: opts.Username,
		Password: opts.Password,
	})
	defer mc.Close()
	if err = mc.Ping(pCtx).Err(); err != nil {
		return nil, gerror.Wrapf(err, "目标成员 %s 不在线，无法切换角色", memberAddr)
	}
	rawNodes, err := mc.ClusterNodes(pCtx).Result()
	if err != nil {
		return nil, gerror.Wrapf(err, "查询成员 %s 集群拓扑失败，请确认已开启 Cluster 模式", memberAddr)
	}

	nodes := parseRedisClusterNodes(rawNodes)
	var selfNode *clusterNodeSummary
	masters := make([]clusterNodeSummary, 0)
	replicaCounts := make(map[string]int)
	for i := range nodes {
		n := &nodes[i]
		if n.IsSelf || strings.EqualFold(n.Addr, memberAddr) {
			selfNode = n
		}
		if n.Failed {
			continue
		}
		if n.IsMaster {
			masters = append(masters, *n)
		} else if n.MasterID != "" {
			replicaCounts[n.MasterID]++
		}
	}
	if selfNode == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "在集群拓扑中未定位到目标成员")
	}

	var msg string
	switch req.TargetRole {
	case "replica":
		if !selfNode.IsMaster {
			msg = fmt.Sprintf("成员 %s 当前已是从副本", memberAddr)
		} else {
			if selfNode.Slots > 0 {
				return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed,
					"主分片 %s 当前持有 %d 个哈希槽，直接转为从副本会导致槽位数据不可用；请先迁空其槽位后再切换",
					memberAddr, selfNode.Slots)
			}
			var destMaster *clusterNodeSummary
			if want := strings.TrimSpace(req.TargetMasterAddr); want != "" {
				wantNorm := normalizeHostPort(want, 6379)
				for i := range masters {
					if strings.EqualFold(masters[i].Addr, wantNorm) && !strings.EqualFold(masters[i].Addr, memberAddr) {
						destMaster = &masters[i]
						break
					}
				}
				if destMaster == nil {
					return nil, gerror.NewCodef(gcode.CodeNotFound, "指定的目标主分片 %s 不存在或不是在线主节点", wantNorm)
				}
			} else {
				destMaster = pickLeastReplicatedMaster(masters, replicaCounts, memberAddr)
				if destMaster == nil {
					return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "集群中无其他可用主分片可供跟随")
				}
			}
			if err = mc.ClusterReplicate(pCtx, destMaster.ID).Err(); err != nil {
				return nil, gerror.Wrapf(err, "执行 CLUSTER REPLICATE 将 %s 切换为 %s 的从副本失败", memberAddr, destMaster.Addr)
			}
			msg = fmt.Sprintf("成员 %s 已在线切换为主分片 %s 的从副本", memberAddr, destMaster.Addr)
		}

	case "master":
		if selfNode.IsMaster {
			msg = fmt.Sprintf("成员 %s 当前已是主分片", memberAddr)
		} else {
			if err = mc.ClusterFailover(pCtx).Err(); err != nil {
				return nil, gerror.Wrapf(err, "执行 CLUSTER FAILOVER 将从副本 %s 提升为主分片失败（请确认其所属主节点在线且集群至少有 3 个主分片达成法定票数）", memberAddr)
			}
			msg = fmt.Sprintf("从副本 %s 已通过 CLUSTER FAILOVER 安全切换为主分片", memberAddr)
		}

	default:
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "目标角色仅支持 master 或 replica")
	}

	// 若该成员存在于托管元数据中，同步更新其记录的角色标签
	extra := parseNodeExtra(target.ExtraJson)
	changed := false
	for i := range extra.ManagedMembers {
		if strings.EqualFold(extra.ManagedMembers[i].Addr, memberAddr) {
			extra.ManagedMembers[i].Role = req.TargetRole
			changed = true
		}
	}
	if changed {
		_ = saveNodeExtra(ctx, target.Id, extra)
	}

	InvalidateCache(target.Id)
	clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(target.Id, 10))

	var refreshed *entity.DataNodes
	_ = dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: target.Id}).Scan(&refreshed)
	_, redisBound := countBoundAppsByDataNode(ctx)
	audit.Record(ctx, "datanode.switch_role", "data_node", target.Name, map[string]any{
		"node_id":     target.Id,
		"member_addr": memberAddr,
		"target_role": req.TargetRole,
	})
	return &v1.SwitchRoleRes{
		Ok:      true,
		Message: msg,
		Node:    toDataNodeItem(refreshed, pool.Slug, redisBound[target.Id]),
	}, nil
}
