package datapool

import (
	"context"
	"fmt"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

// buildManagedContainerName 基于节点/成员显示名构造带 fndeck-auto- 专属标识前缀的托管容器名；
// 与手动 Compose 编排的 fndeck-* 容器天然区分且永不撞名；仅当显示名过滤后为空（例如纯中文名）时回落 fallback。
func buildManagedContainerName(preferred, fallback string) string {
	clean := func(raw string) string {
		s := strings.ToLower(strings.TrimSpace(raw))
		s = memberSlugRe.ReplaceAllString(s, "-")
		s = strings.Trim(s, "-_")
		return s
	}
	slug := clean(preferred)
	if slug == "" {
		slug = clean(fallback)
	}
	if slug == "" {
		slug = "data-node"
	}
	slug = strings.TrimPrefix(slug, "fndeck-auto-")
	slug = strings.TrimPrefix(slug, "fndeck-")
	slug = strings.Trim(slug, "-_")
	if slug == "" {
		slug = "data-node"
	}
	slug = "fndeck-auto-" + slug
	if len(slug) > 96 {
		slug = strings.TrimRight(slug[:96], "-_")
	}
	return slug
}

func volumeNameForContainer(containerName string) string {
	return strings.ReplaceAll(strings.TrimSpace(containerName), "-", "_") + "_data"
}

// pgReplicaBasebackupLines 生成跨镜像兼容的 PG 从库全量同步命令（无 $ 符号，兼容 Compose 转义）：
// - PG 18+/19 Alpine 与全部 Debian 官方镜像使用 gosu；
// - PG 16/17 Alpine 使用 su-exec；
// - 其他精简镜像自动回落到标准 su。
func pgReplicaBasebackupLines(host string, port int, user, dataDir, indent string) []string {
	args := fmt.Sprintf("pg_basebackup -h %s -p %d -U %s -D %s -Fp --compress=server-gzip -Xs -c fast -P -R", host, port, user, dataDir)
	quotedArgs := strings.ReplaceAll(args, "'", "'\"'\"'")
	return []string{
		indent + "if command -v gosu >/dev/null 2>&1; then",
		indent + "  gosu postgres " + args,
		indent + "elif command -v su-exec >/dev/null 2>&1; then",
		indent + "  su-exec postgres " + args,
		indent + "else",
		indent + "  su -s /bin/sh postgres -c '" + quotedArgs + "'",
		indent + "fi",
	}
}

// allocateUniqueManagedTarget 在同一算力节点上校验宿主机端口冲突，并确保新建托管容器名与卷名绝对唯一。
func allocateUniqueManagedTarget(
	ctx context.Context,
	agentNodeUID, desiredContainer string,
	ports []int,
	withSentinel bool,
) (containerName, volumeName string, err error) {
	var allNodes []*entity.DataNodes
	if err = dao.DataNodes.Ctx(ctx).Scan(&allNodes); err != nil {
		return "", "", gerror.Wrap(err, "校验宿主机托管资源冲突失败")
	}
	return resolveUniqueManagedTarget(allNodes, 0, "", agentNodeUID, desiredContainer, ports, withSentinel)
}

// checkManagedPortsConflict 校验原地修改端口时，目标算力节点上的新端口是否已被其他数据节点/成员占用。
func checkManagedPortsConflict(
	ctx context.Context,
	excludeNodeID int64,
	excludeAddr string,
	agentNodeUID string,
	ports []int,
) error {
	if strings.TrimSpace(agentNodeUID) == "" || len(ports) == 0 {
		return nil
	}
	var allNodes []*entity.DataNodes
	if err := dao.DataNodes.Ctx(ctx).Scan(&allNodes); err != nil {
		return gerror.Wrap(err, "校验宿主机端口冲突失败")
	}
	return detectManagedPortConflict(allNodes, excludeNodeID, excludeAddr, agentNodeUID, ports)
}

func detectManagedPortConflict(
	allNodes []*entity.DataNodes,
	excludeNodeID int64,
	excludeAddr string,
	agentNodeUID string,
	ports []int,
) error {
	uid := strings.TrimSpace(agentNodeUID)
	if uid == "" || len(ports) == 0 {
		return nil
	}
	wantPorts := make(map[int]struct{}, len(ports))
	for _, p := range ports {
		if p > 0 {
			wantPorts[p] = struct{}{}
		}
	}
	if len(wantPorts) == 0 {
		return nil
	}
	for _, node := range allNodes {
		if node == nil {
			continue
		}
		extra := parseNodeExtra(node.ExtraJson)
		for _, m := range extra.ManagedMembers {
			if !strings.EqualFold(strings.TrimSpace(m.AgentNodeUid), uid) {
				continue
			}
			if excludeNodeID > 0 && node.Id == excludeNodeID && excludeAddr != "" && strings.EqualFold(m.Addr, excludeAddr) {
				continue
			}
			occupied := []int{m.Port}
			if m.SentinelPort > 0 {
				occupied = append(occupied, m.SentinelPort)
			}
			if node.EngineType == consts.DataEngineRedis && node.Mode == consts.DataModeCluster && m.Port > 0 && m.Port <= 55535 {
				occupied = append(occupied, m.Port+10000)
			}
			for _, op := range occupied {
				if _, hit := wantPorts[op]; hit {
					return gerror.NewCodef(
						gcode.CodeBusinessValidationFailed,
						"目标算力节点端口 %d 已被数据节点「%s」（容器 %s）占用，请更换其他端口",
						op, node.Name, firstNonEmpty(m.ContainerName, m.Addr),
					)
				}
			}
		}
	}
	return nil
}

func resolveUniqueManagedTarget(
	allNodes []*entity.DataNodes,
	excludeNodeID int64,
	excludeAddr string,
	agentNodeUID, desiredContainer string,
	ports []int,
	withSentinel bool,
) (containerName, volumeName string, err error) {
	if err = detectManagedPortConflict(allNodes, excludeNodeID, excludeAddr, agentNodeUID, ports); err != nil {
		return "", "", err
	}
	uid := strings.TrimSpace(agentNodeUID)
	usedContainers := make(map[string]struct{})
	usedVolumes := make(map[string]struct{})
	for _, node := range allNodes {
		if node == nil {
			continue
		}
		extra := parseNodeExtra(node.ExtraJson)
		for _, m := range extra.ManagedMembers {
			if !strings.EqualFold(strings.TrimSpace(m.AgentNodeUid), uid) {
				continue
			}
			if excludeNodeID > 0 && node.Id == excludeNodeID && excludeAddr != "" && strings.EqualFold(m.Addr, excludeAddr) {
				continue
			}
			if c := strings.ToLower(strings.TrimSpace(m.ContainerName)); c != "" {
				usedContainers[c] = struct{}{}
			}
			if v := strings.ToLower(strings.TrimSpace(m.VolumeName)); v != "" {
				usedVolumes[v] = struct{}{}
			}
			if sc := strings.ToLower(strings.TrimSpace(m.SentinelContainer)); sc != "" {
				usedContainers[sc] = struct{}{}
				if sv := strings.ToLower(sentinelVolumeName(sc)); sv != "" {
					usedVolumes[sv] = struct{}{}
				}
			}
		}
	}

	base := buildManagedContainerName(desiredContainer, "data-node")
	isAvailable := func(cand string) bool {
		cKey := strings.ToLower(cand)
		vKey := strings.ToLower(volumeNameForContainer(cand))
		if _, ok := usedContainers[cKey]; ok {
			return false
		}
		if _, ok := usedVolumes[vKey]; ok {
			return false
		}
		if withSentinel {
			scKey := cKey + "-sentinel"
			svKey := strings.ToLower(sentinelVolumeName(cand + "-sentinel"))
			if _, ok := usedContainers[scKey]; ok {
				return false
			}
			if _, ok := usedVolumes[svKey]; ok {
				return false
			}
		}
		return true
	}

	if isAvailable(base) {
		return base, volumeNameForContainer(base), nil
	}
	if len(ports) > 0 && ports[0] > 0 {
		withPort := fmt.Sprintf("%s-%d", base, ports[0])
		if isAvailable(withPort) {
			return withPort, volumeNameForContainer(withPort), nil
		}
	}
	for seq := 2; seq < 1000; seq++ {
		cand := fmt.Sprintf("%s-%d", base, seq)
		if isAvailable(cand) {
			return cand, volumeNameForContainer(cand), nil
		}
	}
	return "", "", gerror.NewCode(gcode.CodeBusinessValidationFailed, "无法为该托管节点分配唯一容器名称，请更换节点名称")
}

// findSharedManagedRefs 检查指定容器名或数据卷名是否仍被其他数据节点记录引用，防止历史异常共享记录误删生产数据。
func findSharedManagedRefs(
	allNodes []*entity.DataNodes,
	excludeNodeID int64,
	agentNodeUID, containerName, volumeName string,
) (containerSharedBy, volumeSharedBy string) {
	uid := strings.TrimSpace(agentNodeUID)
	cTarget := strings.TrimSpace(containerName)
	vTarget := strings.TrimSpace(volumeName)
	for _, node := range allNodes {
		if node == nil || node.Id == excludeNodeID {
			continue
		}
		extra := parseNodeExtra(node.ExtraJson)
		for _, m := range extra.ManagedMembers {
			if !strings.EqualFold(strings.TrimSpace(m.AgentNodeUid), uid) {
				continue
			}
			if containerSharedBy == "" && cTarget != "" &&
				(strings.EqualFold(m.ContainerName, cTarget) || strings.EqualFold(m.SentinelContainer, cTarget)) {
				containerSharedBy = node.Name
			}
			if volumeSharedBy == "" && vTarget != "" &&
				(strings.EqualFold(m.VolumeName, vTarget) || strings.EqualFold(sentinelVolumeName(m.SentinelContainer), vTarget)) {
				volumeSharedBy = node.Name
			}
		}
	}
	return containerSharedBy, volumeSharedBy
}

// cleanupManagedMemberContainersSafely 删除托管成员容器前校验跨节点引用，避免误删被其他节点共享的容器或持久化卷。
func cleanupManagedMemberContainersSafely(
	ctx context.Context,
	ownerNodeID int64,
	m v1.ManagedMemberMeta,
	removeVolume bool,
) (cleanedContainer, cleanedVolume bool, err error) {
	var allNodes []*entity.DataNodes
	_ = dao.DataNodes.Ctx(ctx).Scan(&allNodes)

	cShared, vShared := findSharedManagedRefs(allNodes, ownerNodeID, m.AgentNodeUid, m.ContainerName, m.VolumeName)
	if cShared == "" {
		rmVol := removeVolume && vShared == ""
		if err = callAgentDataContainerRemove(ctx, m.AgentNodeUid, m.ContainerName, m.VolumeName, rmVol); err != nil {
			return false, false, err
		}
		cleanedContainer = true
		cleanedVolume = rmVol
	}
	if m.SentinelContainer != "" {
		sentVol := sentinelVolumeName(m.SentinelContainer)
		scShared, svShared := findSharedManagedRefs(allNodes, ownerNodeID, m.AgentNodeUid, m.SentinelContainer, sentVol)
		if scShared == "" {
			if err = callAgentDataContainerRemove(ctx, m.AgentNodeUid, m.SentinelContainer, sentVol, removeVolume && svShared == ""); err != nil {
				return cleanedContainer, cleanedVolume, err
			}
		}
	}
	return cleanedContainer, cleanedVolume, nil
}
