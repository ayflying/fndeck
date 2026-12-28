package datapool

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
	"github.com/redis/go-redis/v9"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/audit"
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	defaultPGImage    = "postgres:19-alpine"
	defaultRedisImage = "redis:8-alpine"
)

// ProvisionNode 通过在线 Docker 算力节点一键自动部署新建 PG 或 Redis 托管节点，
// 自动生成强随机密码、下发托管容器、探测就绪并加密入库。
func (s *Service) ProvisionNode(ctx context.Context, req *v1.ProvisionNodeReq) (*v1.ProvisionNodeRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	host, err := sanitizeMemberHost(req.Host)
	if err != nil {
		return nil, err
	}
	var pool *entity.DataPools
	if err = dao.DataPools.Ctx(ctx).Where(do.DataPools{Slug: strings.TrimSpace(req.PoolSlug)}).Scan(&pool); err != nil || pool == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标数据池不存在")
	}
	agentNode, err := requireOnlineDockerAgent(ctx, req.AgentNodeUid)
	if err != nil {
		return nil, err
	}

	pwd := generateRandomSecret(22)
	mode := strings.TrimSpace(req.Mode)
	if mode == "" {
		mode = consts.DataModeStandalone
	}
	appendOnly := true
	if req.AppendOnly != nil {
		appendOnly = *req.AppendOnly
	}

	var (
		dsn        string
		masterName string
		memberMeta v1.ManagedMemberMeta
		probeNote  string
	)

	switch pool.EngineType {
	case consts.DataEnginePG:
		if mode != consts.DataModeStandalone && mode != consts.DataModePrimaryReplica {
			mode = consts.DataModeStandalone
		}
		dbName := strings.TrimSpace(req.DbName)
		if dbName == "" {
			dbName = "fndeck_apps"
		}
		maxConn := req.MaxConnections
		if maxConn <= 0 {
			maxConn = 200
		}
		sharedBuf := sanitizePGSharedBuffers(req.SharedBuffers)
		img := strings.TrimSpace(req.Image)
		if img == "" {
			img = defaultPGImage
		}
		desiredName := buildManagedContainerName(req.Name, fmt.Sprintf("pg-%s-%d", safePGDBSlug(dbName), req.Port))
		containerName, volName, err := allocateUniqueManagedTarget(ctx, agentNode.NodeUid, desiredName, []int{req.Port}, false)
		if err != nil {
			return nil, err
		}

		memberMeta = v1.ManagedMemberMeta{
			Addr:           net.JoinHostPort(host, strconv.Itoa(req.Port)),
			AgentNodeUid:   agentNode.NodeUid,
			AgentNodeName:  agentNode.Name,
			ContainerName:  containerName,
			VolumeName:     volName,
			Host:           host,
			Port:           req.Port,
			Role:           "writer",
			Image:          img,
			MaxConnections: maxConn,
			SharedBuffers:  sharedBuf,
			DbName:         dbName,
		}
		spec := buildManagedPGPrimarySpec(memberMeta, pwd)
		spec.CreateOnly = true
		if err = callAgentDataContainerUp(ctx, agentNode.NodeUid, spec); err != nil {
			return nil, err
		}
		dsn = fmt.Sprintf("postgres://fndeck_apps:%s@%s:%d/%s?sslmode=disable", pwd, host, req.Port, dbName)

	case consts.DataEngineRedis:
		if mode == consts.DataModeCluster && req.Port > 55535 {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "Redis Cluster 端口需 <= 55535，以便留出 +10000 总线端口")
		}
		maxMem := req.MaxMemoryMb
		if maxMem < 64 {
			maxMem = 512
		}
		policy := sanitizeRedisPolicy(req.MaxMemoryPolicy)
		img := strings.TrimSpace(req.Image)
		if img == "" {
			img = defaultRedisImage
		}
		desiredName := buildManagedContainerName(req.Name, fmt.Sprintf("redis-%d", req.Port))
		sentPort := req.SentinelPort
		checkPorts := []int{req.Port}
		if mode == consts.DataModeSentinel {
			if sentPort <= 0 {
				sentPort = 26380
			}
			checkPorts = append(checkPorts, sentPort)
			masterName = strings.TrimSpace(req.MasterName)
			if masterName == "" {
				masterName = "mymaster"
			}
		} else if mode == consts.DataModeCluster {
			checkPorts = append(checkPorts, req.Port+10000)
		}
		containerName, volName, err := allocateUniqueManagedTarget(ctx, agentNode.NodeUid, desiredName, checkPorts, mode == consts.DataModeSentinel)
		if err != nil {
			return nil, err
		}

		memberMeta = v1.ManagedMemberMeta{
			Addr:            net.JoinHostPort(host, strconv.Itoa(req.Port)),
			AgentNodeUid:    agentNode.NodeUid,
			AgentNodeName:   agentNode.Name,
			ContainerName:   containerName,
			VolumeName:      volName,
			Host:            host,
			Port:            req.Port,
			SentinelPort:    sentPort,
			Role:            "master",
			Image:           img,
			MaxMemoryMb:     maxMem,
			MaxMemoryPolicy: policy,
			AppendOnly:      appendOnly,
		}
		if mode == consts.DataModeSentinel {
			memberMeta.SentinelAddr = net.JoinHostPort(host, strconv.Itoa(sentPort))
			memberMeta.SentinelContainer = containerName + "-sentinel"
		}

		spec := buildManagedRedisSpec(mode, memberMeta, pwd, "", 0)
		spec.CreateOnly = true
		if err = callAgentDataContainerUp(ctx, agentNode.NodeUid, spec); err != nil {
			return nil, err
		}
		if mode == consts.DataModeSentinel {
			sentSpec := buildManagedRedisSentinelSpec(memberMeta, pwd, masterName, host, req.Port)
			sentSpec.CreateOnly = true
			if err = callAgentDataContainerUp(ctx, agentNode.NodeUid, sentSpec); err != nil {
				// 哨兵启动失败时同步回滚刚创建的数据容器与数据卷，不留残留
				_ = callAgentDataContainerRemove(ctx, agentNode.NodeUid, memberMeta.ContainerName, memberMeta.VolumeName, true)
				return nil, err
			}
			dsn = fmt.Sprintf("redis://:%s@%s:%d", pwd, host, sentPort)
		} else if mode == consts.DataModeCluster {
			dsn = fmt.Sprintf("redis://:%s@%s:%d", pwd, host, req.Port)
		} else {
			dsn = fmt.Sprintf("redis://:%s@%s:%d/0", pwd, host, req.Port)
		}

	default:
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "不支持的数据引擎类型")
	}

	// 容器拉起成功后立即先持久化记录，确保无论后续等待是否超时或页面断开，节点均已在平台可见可删、绝不残留孤儿容器
	dsnCipher, err := crypto.EncryptSecret(dsn)
	if err != nil {
		return nil, gerror.Wrap(err, "加密连接串失败")
	}
	extra := nodeExtra{
		MasterName:     masterName,
		ManagedMembers: []v1.ManagedMemberMeta{memberMeta},
	}
	extraBytes, _ := json.Marshal(extra)
	preview := MaskEndpointPreview(pool.EngineType, dsn)
	initMsg := "容器已启动，正在等待初始化就绪..."

	id, err := dao.DataNodes.Ctx(ctx).Data(do.DataNodes{
		PoolId:          pool.Id,
		Name:            strings.TrimSpace(req.Name),
		EngineType:      pool.EngineType,
		Mode:            mode,
		DsnCipher:       dsnCipher,
		ExtraJson:       string(extraBytes),
		EndpointPreview: preview,
		Status:          consts.NodeStatusOffline,
		LastCheckAt:     gtime.Now(),
		LastError:       initMsg,
	}).InsertAndGetId()
	if err != nil {
		// 仅在写库失败时清理已启动容器，避免孤儿容器残留
		_ = cleanupManagedMemberContainers(context.Background(), memberMeta, true)
		return nil, gerror.Wrap(err, "写入托管数据节点记录失败")
	}
	InvalidateCache(id)
	clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(id, 10))

	// 使用独立超时上下文做短窗口就绪探测，避免客户端断开导致误报；超时后自动转后台续接探测直至上线
	probeCtx, cancelProbe := context.WithTimeout(context.Background(), 35*time.Second)
	var waitErr error
	if pool.EngineType == consts.DataEnginePG {
		waitErr = waitPGReady(probeCtx, dsn, false, 35*time.Second)
	} else {
		waitErr = waitRedisReady(probeCtx, host, req.Port, pwd, 20*time.Second)
	}
	cancelProbe()

	if waitErr == nil {
		if _, _, detectedVer, memberVers, pErr := ProbeConnectionWithVersion(context.Background(), pool.EngineType, mode, dsn, "", masterName); pErr == nil && (detectedVer != "" || len(memberVers) > 0) {
			extra.EngineVersion = detectedVer
			extra.MemberVersions = memberVers
			_ = saveNodeExtra(context.Background(), id, extra)
		}
		_, _ = dao.DataNodes.Ctx(context.Background()).Where(do.DataNodes{Id: id}).Data(do.DataNodes{
			Status:      consts.NodeStatusOnline,
			LastCheckAt: gtime.Now(),
			LastError:   "",
		}).Update()
		InvalidateCache(id)
		clusterbus.Publish(context.Background(), clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(id, 10))
	} else {
		probeNote = "已保存节点记录，容器正在后台初始化（就绪后自动置为在线）：" + truncateStr(waitErr.Error(), 120)
		_, _ = dao.DataNodes.Ctx(context.Background()).Where(do.DataNodes{Id: id}).Data(do.DataNodes{
			LastCheckAt: gtime.Now(),
			LastError:   probeNote,
		}).Update()
		go continueProvisionNodeReadyAsync(id, strings.TrimSpace(req.Name), pool.EngineType, dsn, host, req.Port, pwd)
	}

	var created *entity.DataNodes
	_ = dao.DataNodes.Ctx(context.Background()).Where(do.DataNodes{Id: id}).Scan(&created)
	audit.Record(ctx, "datanode.provision", "data_node", created.Name, map[string]any{
		"node_id":        id,
		"agent_node_uid": agentNode.NodeUid,
		"engine_type":    pool.EngineType,
		"mode":           mode,
		"endpoint":       preview,
	})

	msg := fmt.Sprintf("已在算力节点「%s」自动部署 %s 容器并入池", agentNode.Name, memberMeta.ContainerName)
	if probeNote != "" {
		msg = probeNote
	}
	return &v1.ProvisionNodeRes{
		Node:    toDataNodeItem(created, pool.Slug, 0),
		Message: msg,
	}, nil
}

// ProvisionMember 通过在线 Docker 算力节点一键自动部署并并入新成员（PG 只读从库 / Redis 哨兵或 Cluster 成员）。
func (s *Service) ProvisionMember(ctx context.Context, req *v1.ProvisionMemberReq) (*v1.ProvisionMemberRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	host, err := sanitizeMemberHost(req.Host)
	if err != nil {
		return nil, err
	}
	target, pool, plainDSN, err := loadNodeForExpansion(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	agentNode, err := requireOnlineDockerAgent(ctx, req.AgentNodeUid)
	if err != nil {
		return nil, err
	}

	extra := parseNodeExtra(target.ExtraJson)
	appendOnly := true
	if req.AppendOnly != nil {
		appendOnly = *req.AppendOnly
	}

	var (
		newMeta v1.ManagedMemberMeta
		joinMsg string
	)

	switch target.EngineType {
	case consts.DataEnginePG:
		pg, pErr := parsePGConnectionDSN(plainDSN)
		if pErr != nil {
			return nil, pErr
		}
		replPG, replErr := applyPGPrimaryReplHost(pg, req.PrimaryReplHost)
		if replErr != nil {
			return nil, replErr
		}
		img := strings.TrimSpace(req.Image)
		if img == "" {
			// PG 物理流复制要求主从大版本一致：优先继承原托管主库镜像，无主库元数据时才回落默认镜像
			for _, mm := range extra.ManagedMembers {
				if mm.Role == "writer" && strings.TrimSpace(mm.Image) != "" {
					img = strings.TrimSpace(mm.Image)
					break
				}
			}
			if img == "" {
				img = defaultPGImage
			}
		}
		clusterSlug := buildManagedContainerName(target.Name, "pg-"+safePGDBSlug(pg.DBName))
		desiredSvc := buildManagedContainerName(req.MemberName, fmt.Sprintf("%s-replica-%d", clusterSlug, req.Port))
		svcName, volName, err := allocateUniqueManagedTarget(ctx, agentNode.NodeUid, desiredSvc, []int{req.Port}, false)
		if err != nil {
			return nil, err
		}
		maxConn := 200
		sharedBuf := "128MB"
		if len(extra.ManagedMembers) > 0 {
			if extra.ManagedMembers[0].MaxConnections > 0 {
				maxConn = extra.ManagedMembers[0].MaxConnections
			}
			if extra.ManagedMembers[0].SharedBuffers != "" {
				sharedBuf = extra.ManagedMembers[0].SharedBuffers
			}
		}

		newMeta = v1.ManagedMemberMeta{
			Addr:           net.JoinHostPort(host, strconv.Itoa(req.Port)),
			AgentNodeUid:   agentNode.NodeUid,
			AgentNodeName:  agentNode.Name,
			ContainerName:  svcName,
			VolumeName:     volName,
			Host:           host,
			Port:           req.Port,
			Role:           "reader",
			Image:          img,
			MaxConnections: maxConn,
			SharedBuffers:  sharedBuf,
			DbName:         pg.DBName,
		}
		spec := buildManagedPGReplicaSpec(newMeta, replPG)
		spec.CreateOnly = true
		if err = callAgentDataContainerUp(ctx, agentNode.NodeUid, spec); err != nil {
			return nil, err
		}
		// 容器拉起后第一时间先落盘托管元数据，确保无论等待是否超时或页面断开，界面均可立刻看到并管理/删除该从库，绝不留孤儿容器
		extra.ManagedMembers = upsertManagedMember(extra.ManagedMembers, newMeta)
		_ = saveNodeExtra(context.Background(), target.Id, extra)
		InvalidateCache(target.Id)
		clusterbus.Publish(context.Background(), clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(target.Id, 10))

		// 同步等待 45 秒（避开公网反代超时）：开启服务端 gzip 压缩后中小库通常 5~25 秒内就绪并立即并入；
		// 若因数据库体积较大或跨网链路较慢仍在拉取基线，不再强杀删卷，改为保持已保存状态并在后台续接自动并入。
		readDSN := fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=%s", pg.User, pg.Password, host, req.Port, pg.DBName, pg.SSLMode)
		waitCtx, cancelWait := context.WithTimeout(context.Background(), 45*time.Second)
		waitErr := waitPGReady(waitCtx, readDSN, true, 45*time.Second)
		cancelWait()
		if waitErr != nil {
			joinMsg = fmt.Sprintf("已登记从库容器 %s，正在后台拉取压缩全量快照，同步完成后自动并入集群开启读写分离（也可随时在列表中移除）", svcName)
			go continuePGReplicaJoinAsync(target.Id, target.Name, plainDSN, host, req.Port, readDSN)
		} else {
			if joinMsg, err = joinPGReplica(context.Background(), target, plainDSN, host, req.Port); err != nil {
				joinMsg = fmt.Sprintf("已登记从库容器 %s，暂未完成并入（%s），后台将继续重试并入", svcName, truncateStr(err.Error(), 100))
				go continuePGReplicaJoinAsync(target.Id, target.Name, plainDSN, host, req.Port, readDSN)
			}
		}

	case consts.DataEngineRedis:
		if target.Mode == consts.DataModeStandalone {
			return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "单机模式 Redis 无法直接扩容成员；请先在「修改参数/模式」将其切换为哨兵或分片集群模式")
		}
		opts, oErr := redisclient.ParseUniversalOptions(plainDSN, extra.MasterName)
		if oErr != nil {
			return nil, oErr
		}
		img := strings.TrimSpace(req.Image)
		if img == "" {
			// 扩容成员优先沿用集群现有成员镜像，无托管元数据时回落最新默认镜像
			for _, mm := range extra.ManagedMembers {
				if strings.TrimSpace(mm.Image) != "" {
					img = strings.TrimSpace(mm.Image)
					break
				}
			}
			if img == "" {
				img = defaultRedisImage
			}
		}
		maxMem := req.MaxMemoryMb
		if maxMem < 64 {
			maxMem = 512
		}
		policy := sanitizeRedisPolicy(req.MaxMemoryPolicy)
		desiredSvc := buildManagedContainerName(req.MemberName, fmt.Sprintf("%s-n%d", target.Name, len(opts.Addrs)+1))

		if target.Mode == consts.DataModeSentinel {
			sentPort := req.SentinelPort
			if sentPort <= 0 {
				sentPort = 26380
			}
			svcBase, volName, allocErr := allocateUniqueManagedTarget(ctx, agentNode.NodeUid, desiredSvc, []int{req.Port, sentPort}, true)
			if allocErr != nil {
				return nil, allocErr
			}
			masterName := strings.TrimSpace(extra.MasterName)
			if masterName == "" {
				masterName = "mymaster"
			}
			primaryHost, primaryPort, mErr := resolveSentinelCurrentMaster(ctx, opts.Addrs, masterName)
			if mErr != nil {
				return nil, mErr
			}
			newMeta = v1.ManagedMemberMeta{
				Addr:              net.JoinHostPort(host, strconv.Itoa(req.Port)),
				SentinelAddr:      net.JoinHostPort(host, strconv.Itoa(sentPort)),
				AgentNodeUid:      agentNode.NodeUid,
				AgentNodeName:     agentNode.Name,
				ContainerName:     svcBase,
				SentinelContainer: svcBase + "-sentinel",
				VolumeName:        volName,
				Host:              host,
				Port:              req.Port,
				SentinelPort:      sentPort,
				Role:              "replica",
				Image:             img,
				MaxMemoryMb:       maxMem,
				MaxMemoryPolicy:   policy,
				AppendOnly:        appendOnly,
			}
			dataSpec := buildManagedRedisSpec(consts.DataModeSentinel, newMeta, opts.Password, primaryHost, primaryPort)
			dataSpec.CreateOnly = true
			if err = callAgentDataContainerUp(ctx, agentNode.NodeUid, dataSpec); err != nil {
				return nil, err
			}
			sentSpec := buildManagedRedisSentinelSpec(newMeta, opts.Password, masterName, primaryHost, primaryPort)
			sentSpec.CreateOnly = true
			if err = callAgentDataContainerUp(ctx, agentNode.NodeUid, sentSpec); err != nil {
				_ = cleanupManagedMemberContainers(ctx, newMeta, true)
				return nil, err
			}
			// 容器拉起后第一时间保存托管元数据，避免等待超时或断连导致宿主机残留孤儿容器
			extra.ManagedMembers = upsertManagedMember(extra.ManagedMembers, newMeta)
			_ = saveNodeExtra(context.Background(), target.Id, extra)
			InvalidateCache(target.Id)
			clusterbus.Publish(context.Background(), clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(target.Id, 10))

			waitCtx, cancelWait := context.WithTimeout(context.Background(), 20*time.Second)
			waitErr := waitRedisReady(waitCtx, host, req.Port, opts.Password, 20*time.Second)
			cancelWait()
			if waitErr != nil {
				joinMsg = fmt.Sprintf("已登记哨兵与从库容器 %s，正在后台等待就绪并自动并入集群", svcBase)
				go continueRedisMemberJoinAsync(target.Id, target.Name, target.Mode, plainDSN, opts.Password, host, req.Port, sentPort, "replica")
			} else {
				time.Sleep(1500 * time.Millisecond)
				if joinMsg, err = joinRedisSentinelMember(context.Background(), target, plainDSN, host, req.Port, sentPort); err != nil {
					joinMsg = fmt.Sprintf("已登记哨兵与从库容器 %s，暂未完成并入（%s），后台将继续重试并入", svcBase, truncateStr(err.Error(), 100))
					go continueRedisMemberJoinAsync(target.Id, target.Name, target.Mode, plainDSN, opts.Password, host, req.Port, sentPort, "replica")
				}
			}
		} else {
			if req.Port > 55535 {
				return nil, gerror.NewCode(gcode.CodeValidationFailed, "Redis Cluster 端口需 <= 55535")
			}
			svcBase, volName, allocErr := allocateUniqueManagedTarget(ctx, agentNode.NodeUid, desiredSvc, []int{req.Port, req.Port + 10000}, false)
			if allocErr != nil {
				return nil, allocErr
			}
			role := strings.TrimSpace(req.Role)
			if role == "" {
				role = "master"
			}
			newMeta = v1.ManagedMemberMeta{
				Addr:            net.JoinHostPort(host, strconv.Itoa(req.Port)),
				AgentNodeUid:    agentNode.NodeUid,
				AgentNodeName:   agentNode.Name,
				ContainerName:   svcBase,
				VolumeName:      volName,
				Host:            host,
				Port:            req.Port,
				Role:            role,
				Image:           img,
				MaxMemoryMb:     maxMem,
				MaxMemoryPolicy: policy,
				AppendOnly:      appendOnly,
			}
			spec := buildManagedRedisSpec(consts.DataModeCluster, newMeta, opts.Password, "", 0)
			spec.CreateOnly = true
			if err = callAgentDataContainerUp(ctx, agentNode.NodeUid, spec); err != nil {
				return nil, err
			}
			// 容器拉起后第一时间保存托管元数据，避免等待超时或断连导致宿主机残留孤儿容器
			extra.ManagedMembers = upsertManagedMember(extra.ManagedMembers, newMeta)
			_ = saveNodeExtra(context.Background(), target.Id, extra)
			InvalidateCache(target.Id)
			clusterbus.Publish(context.Background(), clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(target.Id, 10))

			waitCtx, cancelWait := context.WithTimeout(context.Background(), 20*time.Second)
			waitErr := waitRedisReady(waitCtx, host, req.Port, opts.Password, 20*time.Second)
			cancelWait()
			if waitErr != nil {
				joinMsg = fmt.Sprintf("已登记 Cluster 成员容器 %s，正在后台等待就绪并自动并入集群", svcBase)
				go continueRedisMemberJoinAsync(target.Id, target.Name, target.Mode, plainDSN, opts.Password, host, req.Port, 0, role)
			} else {
				if joinMsg, err = joinRedisClusterMember(context.Background(), target, plainDSN, host, req.Port, role); err != nil {
					joinMsg = fmt.Sprintf("已登记 Cluster 成员容器 %s，暂未完成并入（%s），后台将继续重试并入", svcBase, truncateStr(err.Error(), 100))
					go continueRedisMemberJoinAsync(target.Id, target.Name, target.Mode, plainDSN, opts.Password, host, req.Port, 0, role)
				}
			}
		}

	default:
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "不支持的数据引擎类型")
	}

	// 持久化新托管成员元数据（按 Addr/Role 去重更新）
	extra.ManagedMembers = upsertManagedMember(extra.ManagedMembers, newMeta)
	_ = saveNodeExtra(ctx, target.Id, extra)

	InvalidateCache(target.Id)
	clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(target.Id, 10))

	var refreshed *entity.DataNodes
	_ = dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: target.Id}).Scan(&refreshed)
	pgBound, redisBound := countBoundAppsByDataNode(ctx)
	bound := pgBound[target.Id]
	if target.EngineType == consts.DataEngineRedis {
		bound = redisBound[target.Id]
	}

	audit.Record(ctx, "datanode.provision_member", "data_node", target.Name, map[string]any{
		"node_id":        target.Id,
		"agent_node_uid": agentNode.NodeUid,
		"member_addr":    newMeta.Addr,
		"role":           newMeta.Role,
	})
	return &v1.ProvisionMemberRes{
		Ok:      true,
		Message: fmt.Sprintf("已在算力节点「%s」部署并入池：%s", agentNode.Name, joinMsg),
		Node:    toDataNodeItem(refreshed, pool.Slug, bound),
	}, nil
}

// UpdateManagedNode 在线修改算力托管 PG/Redis 的运行参数与部署模式（保留数据卷原地无损重建）。
func (s *Service) UpdateManagedNode(ctx context.Context, req *v1.UpdateManagedNodeReq) (*v1.UpdateManagedNodeRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	target, pool, plainDSN, err := loadNodeForExpansion(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	extra := parseNodeExtra(target.ExtraJson)
	if len(extra.ManagedMembers) == 0 {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前节点为手动/外部接入，无法自动修改容器参数；请前往外部编排或数据库控制台修改")
	}

	nextMode := strings.TrimSpace(req.Mode)
	if nextMode == "" {
		nextMode = target.Mode
	}
	targetAddr := strings.TrimSpace(req.TargetAddr)

	var msg string
	switch target.EngineType {
	case consts.DataEnginePG:
		msg, err = updateManagedPGNode(ctx, target, plainDSN, &extra, nextMode, targetAddr, req)
	case consts.DataEngineRedis:
		msg, err = updateManagedRedisNode(ctx, target, plainDSN, &extra, nextMode, targetAddr, req)
	default:
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "不支持的数据引擎类型")
	}
	if err != nil {
		return nil, err
	}
	// 容器镜像或配置重建后清空旧版本缓存，以便刷新列表或详情时立即采集最新数据库版本
	if strings.TrimSpace(req.Image) != "" {
		extra.EngineVersion = ""
		extra.MemberVersions = nil
		_ = saveNodeExtra(ctx, target.Id, extra)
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

	audit.Record(ctx, "datanode.update_managed", "data_node", target.Name, map[string]any{
		"node_id":   target.Id,
		"next_mode": nextMode,
		"message":   msg,
	})
	return &v1.UpdateManagedNodeRes{
		Ok:      true,
		Message: msg,
		Node:    toDataNodeItem(refreshed, pool.Slug, bound),
	}, nil
}

func updateManagedPGNode(ctx context.Context, target *entity.DataNodes, plainDSN string, extra *nodeExtra, nextMode, targetAddr string, req *v1.UpdateManagedNodeReq) (string, error) {
	pg, err := parsePGConnectionDSN(plainDSN)
	if err != nil {
		return "", err
	}

	// 若主从显式降回单机模式，同步彻底清理只读从库容器及数据卷，不留残留
	if target.Mode == consts.DataModePrimaryReplica && nextMode == consts.DataModeStandalone {
		kept := make([]v1.ManagedMemberMeta, 0, len(extra.ManagedMembers))
		for _, m := range extra.ManagedMembers {
			if m.Role == "reader" {
				_ = cleanupManagedMemberContainers(ctx, m, true)
				continue
			}
			kept = append(kept, m)
		}
		extra.ManagedMembers = kept
		_ = saveNodeExtra(ctx, target.Id, *extra)
		_, _ = dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: target.Id}).Data(do.DataNodes{
			Mode:          consts.DataModeStandalone,
			ReadDsnCipher: "",
			LastCheckAt:   gtime.Now(),
		}).Update()
	}

	rebuilt := 0
	writerEndpointChanged := false
	nextWriteDSN := plainDSN
	nextReadDSN := ""
	if strings.TrimSpace(target.ReadDsnCipher) != "" {
		nextReadDSN, _ = crypto.DecryptSecret(target.ReadDsnCipher)
	}

	for i := range extra.ManagedMembers {
		m := &extra.ManagedMembers[i]
		if targetAddr != "" && !strings.EqualFold(m.Addr, targetAddr) {
			continue
		}
		if req.MaxConnections > 0 {
			m.MaxConnections = req.MaxConnections
		}
		if strings.TrimSpace(req.SharedBuffers) != "" {
			m.SharedBuffers = sanitizePGSharedBuffers(req.SharedBuffers)
		}
		if strings.TrimSpace(req.Image) != "" {
			m.Image = strings.TrimSpace(req.Image)
		}
		if (strings.TrimSpace(req.Host) != "" || req.Port > 0) && (targetAddr != "" || len(extra.ManagedMembers) == 1 || m.Role == "writer") {
			if targetAddr != "" || m.Role == "writer" {
				oldHost, oldPort, oldAddr := m.Host, m.Port, m.Addr
				if _, _, epErr := applyManagedMemberEndpointUpdate(m, req.Host, req.Port); epErr != nil {
					return "", epErr
				}
				if m.Port != oldPort {
					if cErr := checkManagedPortsConflict(ctx, target.Id, oldAddr, m.AgentNodeUid, []int{m.Port}); cErr != nil {
						return "", cErr
					}
				}
				if m.Role == "writer" && (m.Host != oldHost || m.Port != oldPort) {
					writerEndpointChanged = true
				}
			}
		}

		var spec tunnel.DataContainerSpec
		if m.Role == "reader" {
			spec = buildManagedPGReplicaSpec(*m, pg)
		} else {
			spec = buildManagedPGPrimarySpec(*m, pg.Password)
		}
		if err = callAgentDataContainerUp(ctx, m.AgentNodeUid, spec); err != nil {
			return "", gerror.Wrapf(err, "原地重建 PG 托管容器 %s 失败", m.ContainerName)
		}
		rebuilt++
		if m.Role == "writer" {
			pg.Host = m.Host
			pg.Port = m.Port
			nextWriteDSN = fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=%s", pg.User, pg.Password, m.Host, m.Port, pg.DBName, pg.SSLMode)
		} else if m.Role == "reader" {
			nextReadDSN = fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=%s", pg.User, pg.Password, m.Host, m.Port, pg.DBName, pg.SSLMode)
		}
	}

	// 若主库地址或端口发生变更且只指定更新了主库成员，自动联动重建所有只读从库以同步新的 primary_conninfo，防止流复制断链
	if writerEndpointChanged && targetAddr != "" && nextMode == consts.DataModePrimaryReplica {
		for i := range extra.ManagedMembers {
			m := &extra.ManagedMembers[i]
			if m.Role != "reader" || strings.EqualFold(m.Addr, targetAddr) {
				continue
			}
			spec := buildManagedPGReplicaSpec(*m, pg)
			if err = callAgentDataContainerUp(ctx, m.AgentNodeUid, spec); err != nil {
				return "", gerror.Wrapf(err, "主库端点变更后同步更新 PG 只读从库 %s 失败", m.ContainerName)
			}
			rebuilt++
		}
	}

	updateData := do.DataNodes{
		Mode:        nextMode,
		LastCheckAt: gtime.Now(),
		LastError:   "",
	}
	if nextWriteDSN != plainDSN {
		if c, cErr := crypto.EncryptSecret(nextWriteDSN); cErr == nil {
			updateData.DsnCipher = c
			updateData.EndpointPreview = MaskEndpointPreview(consts.DataEnginePG, nextWriteDSN)
		}
	}
	if nextMode == consts.DataModePrimaryReplica && nextReadDSN != "" {
		if c, cErr := crypto.EncryptSecret(nextReadDSN); cErr == nil {
			updateData.ReadDsnCipher = c
		}
	}
	eb, _ := json.Marshal(extra)
	updateData.ExtraJson = string(eb)
	if _, err = dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: target.Id}).Data(updateData).Update(); err != nil {
		return "", gerror.Wrap(err, "保存 PG 托管变更失败")
	}
	return fmt.Sprintf("已原地更新 %d 个 PostgreSQL 托管容器（数据卷完整保留，当前模式：%s）", rebuilt, nextMode), nil
}

func updateManagedRedisNode(ctx context.Context, target *entity.DataNodes, plainDSN string, extra *nodeExtra, nextMode, targetAddr string, req *v1.UpdateManagedNodeReq) (string, error) {
	opts, err := redisclient.ParseUniversalOptions(plainDSN, extra.MasterName)
	if err != nil {
		return "", err
	}
	modeChanged := nextMode != target.Mode
	if modeChanged && len(extra.ManagedMembers) > 1 {
		return "", gerror.NewCode(gcode.CodeBusinessValidationFailed,
			"当前集群包含多个成员节点；切换运行模式（如集群转单机/哨兵）前请先移除多余成员，仅保留 1 台主节点后再切换")
	}

	if nextMode == consts.DataModeSentinel {
		if strings.TrimSpace(req.MasterName) != "" {
			extra.MasterName = strings.TrimSpace(req.MasterName)
		}
		if extra.MasterName == "" {
			extra.MasterName = "mymaster"
		}
	}

	// 记录旧哨兵容器，若从 sentinel 切出则需要停删哨兵容器
	var primaryHost string
	var primaryPort int
	if nextMode == consts.DataModeSentinel && target.Mode == consts.DataModeSentinel {
		primaryHost, primaryPort, _ = resolveSentinelCurrentMaster(ctx, opts.Addrs, extra.MasterName)
	}

	rebuilt := 0
	newAddrs := make([]string, 0, len(extra.ManagedMembers))
	for i := range extra.ManagedMembers {
		m := &extra.ManagedMembers[i]
		shouldUpdate := modeChanged || targetAddr == "" || strings.EqualFold(m.Addr, targetAddr) || strings.EqualFold(m.SentinelAddr, targetAddr)
		if shouldUpdate {
			if req.MaxMemoryMb >= 64 {
				m.MaxMemoryMb = req.MaxMemoryMb
			}
			if strings.TrimSpace(req.MaxMemoryPolicy) != "" {
				m.MaxMemoryPolicy = sanitizeRedisPolicy(req.MaxMemoryPolicy)
			}
			if req.AppendOnly != nil {
				m.AppendOnly = *req.AppendOnly
			}
			if strings.TrimSpace(req.Image) != "" {
				m.Image = strings.TrimSpace(req.Image)
			}
			hostChanged, portChanged := false, false
			if (strings.TrimSpace(req.Host) != "" || req.Port > 0) && (targetAddr != "" || len(extra.ManagedMembers) == 1) {
				var epErr error
				hostChanged, portChanged, epErr = applyManagedMemberEndpointUpdate(m, req.Host, req.Port)
				if epErr != nil {
					return "", epErr
				}
			}
			if nextMode == consts.DataModeCluster && m.Port > 55535 {
				return "", gerror.NewCode(gcode.CodeValidationFailed, "切换为 Redis Cluster 模式时端口需 <= 55535（需映射 +10000 总线端口）")
			}

			// 若从 sentinel 切到 standalone / cluster，彻底清理原哨兵容器及其配置卷
			if target.Mode == consts.DataModeSentinel && nextMode != consts.DataModeSentinel && m.SentinelContainer != "" {
				_ = callAgentDataContainerRemove(ctx, m.AgentNodeUid, m.SentinelContainer, sentinelVolumeName(m.SentinelContainer), true)
				m.SentinelContainer = ""
				m.SentinelAddr = ""
				m.SentinelPort = 0
			}

			replHost, replPort := "", 0
			if nextMode == consts.DataModeSentinel && m.Role == "replica" && primaryHost != "" {
				replHost, replPort = primaryHost, primaryPort
			}
			spec := buildManagedRedisSpec(nextMode, *m, opts.Password, replHost, replPort)
			if err = callAgentDataContainerUp(ctx, m.AgentNodeUid, spec); err != nil {
				return "", gerror.Wrapf(err, "原地重建 Redis 托管容器 %s 失败", m.ContainerName)
			}

			if nextMode == consts.DataModeSentinel {
				sentinelPortChanged := false
				if req.SentinelPort > 0 {
					if req.SentinelPort != m.SentinelPort {
						sentinelPortChanged = true
					}
					m.SentinelPort = req.SentinelPort
				}
				if m.SentinelPort <= 0 {
					m.SentinelPort = 26380
				}
				if m.SentinelContainer == "" {
					m.SentinelContainer = m.ContainerName + "-sentinel"
				}
				// IP 或端口变更时重置哨兵配置卷（不含业务数据），确保 sentinel.conf 重新写入最新 announce-ip / monitor
				if (hostChanged || portChanged || sentinelPortChanged) && m.SentinelContainer != "" {
					_ = callAgentDataContainerRemove(ctx, m.AgentNodeUid, m.SentinelContainer, sentinelVolumeName(m.SentinelContainer), true)
				}
				m.SentinelAddr = net.JoinHostPort(m.Host, strconv.Itoa(m.SentinelPort))
				pHost, pPort := m.Host, m.Port
				if primaryHost != "" && m.Role == "replica" {
					pHost, pPort = primaryHost, primaryPort
				}
				sentSpec := buildManagedRedisSentinelSpec(*m, opts.Password, extra.MasterName, pHost, pPort)
				if err = callAgentDataContainerUp(ctx, m.AgentNodeUid, sentSpec); err != nil {
					return "", gerror.Wrapf(err, "拉起哨兵容器 %s 失败", m.SentinelContainer)
				}
			}
			rebuilt++
		}

		// 汇总最新连接串入口地址
		if nextMode == consts.DataModeSentinel {
			newAddrs = append(newAddrs, formatRedisMemberURI(opts.Username, opts.Password, m.Host, m.SentinelPort, opts.TLSConfig != nil))
		} else if nextMode == consts.DataModeCluster {
			newAddrs = append(newAddrs, formatRedisMemberURI(opts.Username, opts.Password, m.Host, m.Port, opts.TLSConfig != nil))
		} else {
			newAddrs = append(newAddrs, fmt.Sprintf("redis://:%s@%s:%d/0", opts.Password, m.Host, m.Port))
		}
	}

	nextDSN := strings.Join(newAddrs, ",")
	if len(newAddrs) == 0 {
		nextDSN = plainDSN
	}
	cipher, err := crypto.EncryptSecret(nextDSN)
	if err != nil {
		return "", gerror.Wrap(err, "加密更新后的 Redis 连接串失败")
	}
	if nextMode != consts.DataModeSentinel {
		extra.MasterName = ""
	}
	eb, _ := json.Marshal(extra)
	if _, err = dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: target.Id}).Data(do.DataNodes{
		Mode:            nextMode,
		DsnCipher:       cipher,
		EndpointPreview: MaskEndpointPreview(consts.DataEngineRedis, nextDSN),
		ExtraJson:       string(eb),
		Status:          consts.NodeStatusOnline,
		LastCheckAt:     gtime.Now(),
		LastError:       "",
	}).Update(); err != nil {
		return "", gerror.Wrap(err, "保存 Redis 托管变更失败")
	}
	if modeChanged {
		return fmt.Sprintf("已保留数据卷并将 Redis 模式切换为 %s（重建 %d 个容器）", nextMode, rebuilt), nil
	}
	return fmt.Sprintf("已原地更新 %d 个 Redis 托管容器参数（数据卷完整保留）", rebuilt), nil
}

// ---------- 容器规格构造器与 Agent 隧道调用 ----------

// applyManagedMemberEndpointUpdate 统一校验并更新托管成员的对外可达 IP 与映射端口，同步刷新 Addr。
func applyManagedMemberEndpointUpdate(m *v1.ManagedMemberMeta, newHost string, newPort int) (hostChanged, portChanged bool, err error) {
	if m == nil {
		return false, false, nil
	}
	if strings.TrimSpace(newHost) != "" {
		cleanHost, hErr := sanitizeMemberHost(newHost)
		if hErr != nil {
			return false, false, hErr
		}
		if cleanHost != m.Host {
			m.Host = cleanHost
			hostChanged = true
		}
	}
	if newPort > 0 && newPort != m.Port {
		m.Port = newPort
		portChanged = true
	}
	if hostChanged || portChanged {
		m.Addr = net.JoinHostPort(m.Host, strconv.Itoa(m.Port))
	}
	return hostChanged, portChanged, nil
}

// parsePGImageMajor 解析 PostgreSQL 镜像标签的主版本号（如 postgres:19-alpine -> 19，postgres:latest -> 19）。
func parsePGImageMajor(image string) int {
	ref := strings.TrimSpace(image)
	if ref == "" {
		return 19
	}
	if at := strings.IndexByte(ref, '@'); at >= 0 {
		ref = ref[:at]
	}
	lastSlash := strings.LastIndexByte(ref, '/')
	lastColon := strings.LastIndexByte(ref, ':')
	if lastColon <= lastSlash {
		return 19
	}
	tag := strings.TrimSpace(ref[lastColon+1:])
	if tag == "" || strings.EqualFold(tag, "latest") || strings.EqualFold(tag, "alpine") {
		return 19
	}
	digits := 0
	for digits < len(tag) && tag[digits] >= '0' && tag[digits] <= '9' {
		digits++
	}
	if digits == 0 {
		return 19
	}
	major, err := strconv.Atoi(tag[:digits])
	if err != nil || major <= 0 {
		return 19
	}
	return major
}

// pgImageLayout 根据 PostgreSQL 主版本返回官方卷挂载点与 PGDATA 目录：
// - PG 18+ 官方镜像要求卷挂在 /var/lib/postgresql，数据存放在 /var/lib/postgresql/<major>/docker；
// - PG 17 及以下沿用传统 /var/lib/postgresql/data，保证存量 PG 16/17 容器原地重建不破卷。
func pgImageLayout(image string) (mountPath, pgDataDir string) {
	major := parsePGImageMajor(image)
	if major >= 18 {
		return "/var/lib/postgresql", fmt.Sprintf("/var/lib/postgresql/%d/docker", major)
	}
	return "/var/lib/postgresql/data", "/var/lib/postgresql/data"
}

func buildManagedPGPrimarySpec(m v1.ManagedMemberMeta, pwd string) tunnel.DataContainerSpec {
	maxConn := m.MaxConnections
	if maxConn <= 0 {
		maxConn = 200
	}
	sharedBuf := sanitizePGSharedBuffers(m.SharedBuffers)
	mountPath, dataDir := pgImageLayout(m.Image)
	hbaPath := dataDir + "/pg_hba.conf"
	// 零 $ 绝对路径启动脚本：自动放行 replication 权限并开启流复制与自定义参数
	script := fmt.Sprintf(
		`mkdir -p /docker-entrypoint-initdb.d
printf '%%s\n' 'grep -q "host replication all all" "%s" || echo "host replication all all scram-sha-256" >> "%s"' > /docker-entrypoint-initdb.d/99-enable-repl.sh
chmod +x /docker-entrypoint-initdb.d/99-enable-repl.sh
if [ -f "%s" ] && ! grep -q "host replication all all" "%s"; then
  echo "host replication all all scram-sha-256" >> "%s"
fi
exec docker-entrypoint.sh postgres -c wal_level=replica -c max_wal_senders=10 -c max_replication_slots=10 -c hot_standby=on -c max_connections=%d -c shared_buffers=%s`,
		hbaPath, hbaPath, hbaPath, hbaPath, hbaPath, maxConn, sharedBuf,
	)
	env := []string{
		"TZ=Asia/Shanghai",
		"POSTGRES_USER=fndeck_apps",
		"POSTGRES_PASSWORD=" + pwd,
		"POSTGRES_DB=" + m.DbName,
	}
	if mountPath == "/var/lib/postgresql" {
		env = append(env, "PGDATA="+dataDir)
	}
	return tunnel.DataContainerSpec{
		ContainerName: m.ContainerName,
		Image:         m.Image,
		VolumeName:    m.VolumeName,
		MountPath:     mountPath,
		Ports:         []tunnel.DataPortBinding{{HostPort: m.Port, ContainerPort: 5432}},
		Env:           env,
		Entrypoint:    []string{"/bin/sh", "-c", script},
	}
}

func buildManagedPGReplicaSpec(m v1.ManagedMemberMeta, pg *parsedPGDSN) tunnel.DataContainerSpec {
	maxConn := m.MaxConnections
	if maxConn <= 0 {
		maxConn = 200
	}
	sharedBuf := sanitizePGSharedBuffers(m.SharedBuffers)
	mountPath, dataDir := pgImageLayout(m.Image)
	// 始终通过命令行 -c primary_conninfo 覆盖 postgresql.auto.conf 中的旧连接串，确保主库改端口或换 IP 后从库无缝重连
	primaryConnInfo := fmt.Sprintf("host=%s port=%d user=%s password=%s sslmode=prefer", pg.Host, pg.Port, pg.User, pg.Password)
	basebackupCmd := strings.Join(pgReplicaBasebackupLines(pg.Host, pg.Port, pg.User, dataDir, "  "), "\n")
	script := fmt.Sprintf(
		`set -e
mkdir -p %s
chown -R postgres:postgres %s
chmod 700 %s
if [ ! -s %s/postgresql.conf ] || [ ! -f %s/standby.signal ]; then
  find %s -mindepth 1 -delete
%s
fi
exec docker-entrypoint.sh postgres -c hot_standby=on -c max_connections=%d -c shared_buffers=%s -c "primary_conninfo=%s"`,
		dataDir, dataDir, dataDir, dataDir, dataDir, dataDir, basebackupCmd, maxConn, sharedBuf, primaryConnInfo,
	)
	env := []string{
		"TZ=Asia/Shanghai",
		"PGPASSWORD=" + pg.Password,
	}
	if mountPath == "/var/lib/postgresql" {
		env = append(env, "PGDATA="+dataDir)
	}
	return tunnel.DataContainerSpec{
		ContainerName: m.ContainerName,
		Image:         m.Image,
		VolumeName:    m.VolumeName,
		MountPath:     mountPath,
		Ports:         []tunnel.DataPortBinding{{HostPort: m.Port, ContainerPort: 5432}},
		Env:           env,
		Entrypoint:    []string{"/bin/sh", "-c", script},
	}
}

func buildManagedRedisSpec(mode string, m v1.ManagedMemberMeta, pwd, replicaOfHost string, replicaOfPort int) tunnel.DataContainerSpec {
	maxMem := m.MaxMemoryMb
	if maxMem < 64 {
		maxMem = 512
	}
	policy := sanitizeRedisPolicy(m.MaxMemoryPolicy)
	aof := "yes"
	if !m.AppendOnly {
		aof = "no"
	}
	// 统一使用 --port <m.Port> 并映射 m.Port:m.Port，使 standalone ↔ sentinel ↔ cluster 切换无需改内部端口
	cmd := []string{
		"redis-server",
		"--port", strconv.Itoa(m.Port),
		"--appendonly", aof,
		"--maxmemory", fmt.Sprintf("%dmb", maxMem),
		"--maxmemory-policy", policy,
	}
	if pwd != "" {
		cmd = append(cmd, "--requirepass", pwd, "--masterauth", pwd)
	}
	ports := []tunnel.DataPortBinding{{HostPort: m.Port, ContainerPort: m.Port}}

	if mode == consts.DataModeCluster {
		busPort := m.Port + 10000
		ports = append(ports, tunnel.DataPortBinding{HostPort: busPort, ContainerPort: busPort})
		cmd = append(cmd,
			"--cluster-enabled", "yes",
			"--cluster-config-file", "/data/nodes.conf",
			"--cluster-node-timeout", "5000",
			"--cluster-announce-ip", m.Host,
			"--cluster-announce-port", strconv.Itoa(m.Port),
			"--cluster-announce-bus-port", strconv.Itoa(busPort),
		)
	} else if mode == consts.DataModeSentinel {
		cmd = append(cmd,
			"--replica-announce-ip", m.Host,
			"--replica-announce-port", strconv.Itoa(m.Port),
		)
		if replicaOfHost != "" && replicaOfPort > 0 {
			cmd = append(cmd, "--replicaof", replicaOfHost, strconv.Itoa(replicaOfPort))
		}
	}

	return tunnel.DataContainerSpec{
		ContainerName: m.ContainerName,
		Image:         m.Image,
		VolumeName:    m.VolumeName,
		MountPath:     "/data",
		Ports:         ports,
		Env:           []string{"TZ=Asia/Shanghai"},
		Cmd:           cmd,
		MemoryMB:      maxMem,
	}
}

func buildManagedRedisSentinelSpec(m v1.ManagedMemberMeta, pwd, masterName, primaryHost string, primaryPort int) tunnel.DataContainerSpec {
	sentPort := m.SentinelPort
	if sentPort <= 0 {
		sentPort = 26380
	}
	sentName := m.SentinelContainer
	if sentName == "" {
		sentName = m.ContainerName + "-sentinel"
	}
	sentVol := sentinelVolumeName(sentName)
	authLine := ""
	if pwd != "" {
		authLine = fmt.Sprintf(`  echo "sentinel auth-pass %s %s" >> /data/sentinel.conf`, masterName, escapeShellDoubleQuote(pwd))
	}
	script := strings.Join([]string{
		`if [ ! -f /data/sentinel.conf ]; then`,
		fmt.Sprintf(`  echo "port %d" > /data/sentinel.conf`, sentPort),
		fmt.Sprintf(`  echo "sentinel announce-ip %s" >> /data/sentinel.conf`, m.Host),
		fmt.Sprintf(`  echo "sentinel announce-port %d" >> /data/sentinel.conf`, sentPort),
		fmt.Sprintf(`  echo "sentinel monitor %s %s %d 2" >> /data/sentinel.conf`, masterName, primaryHost, primaryPort),
		authLine,
		fmt.Sprintf(`  echo "sentinel down-after-milliseconds %s 5000" >> /data/sentinel.conf`, masterName),
		fmt.Sprintf(`  echo "sentinel failover-timeout %s 15000" >> /data/sentinel.conf`, masterName),
		fmt.Sprintf(`  echo "sentinel parallel-syncs %s 1" >> /data/sentinel.conf`, masterName),
		`fi`,
		`exec redis-sentinel /data/sentinel.conf`,
	}, "\n")
	return tunnel.DataContainerSpec{
		ContainerName: sentName,
		Image:         m.Image,
		VolumeName:    sentVol,
		MountPath:     "/data",
		Ports:         []tunnel.DataPortBinding{{HostPort: sentPort, ContainerPort: sentPort}},
		Env:           []string{"TZ=Asia/Shanghai"},
		Entrypoint:    []string{"/bin/sh", "-c", script},
		MemoryMB:      128,
	}
}

func requireOnlineDockerAgent(ctx context.Context, nodeUID string) (*entity.Nodes, error) {
	uid := strings.TrimSpace(nodeUID)
	if uid == "" {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "必须选择一台在线算力节点")
	}
	var node *entity.Nodes
	if err := dao.Nodes.Ctx(ctx).Where(do.Nodes{NodeUid: uid}).Scan(&node); err != nil || node == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "指定的算力节点不存在")
	}
	if node.DriverType != consts.DriverDocker {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "算力自动部署数据节点一期仅支持 docker 驱动节点")
	}
	if !tunnel.DefaultHub().IsOnline(node.NodeUid) {
		return nil, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "算力节点「%s」当前离线，请确认 Agent 已连接后再试", node.Name)
	}
	return node, nil
}

func callAgentDataContainerUp(ctx context.Context, nodeUID string, spec tunnel.DataContainerSpec) error {
	cCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	var res tunnel.DataContainerUpResult
	if err := tunnel.DefaultHub().CallControl(cCtx, nodeUID, tunnel.CmdDataContainerUp, spec, &res); err != nil {
		return gerror.Wrapf(err, "通知算力节点 %s 启动数据容器 %s 失败（若提示未知指令请先更新该节点的 fndeck-agent 至最新版）", nodeUID, spec.ContainerName)
	}
	return nil
}

func sentinelVolumeName(sentContainer string) string {
	name := strings.TrimSpace(sentContainer)
	if name == "" {
		return ""
	}
	return strings.ReplaceAll(name, "-", "_") + "_data"
}

// cleanupManagedMemberContainers 彻底清理单个托管成员关联的容器（含哨兵容器）及对应持久化卷。
func cleanupManagedMemberContainers(ctx context.Context, m v1.ManagedMemberMeta, removeVolume bool) error {
	if err := callAgentDataContainerRemove(ctx, m.AgentNodeUid, m.ContainerName, m.VolumeName, removeVolume); err != nil {
		return err
	}
	if m.SentinelContainer != "" {
		if err := callAgentDataContainerRemove(ctx, m.AgentNodeUid, m.SentinelContainer, sentinelVolumeName(m.SentinelContainer), removeVolume); err != nil {
			return err
		}
	}
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func callAgentDataContainerRemove(ctx context.Context, nodeUID, containerName, volumeName string, removeVolume bool) error {
	if strings.TrimSpace(nodeUID) == "" || strings.TrimSpace(containerName) == "" {
		return nil
	}
	cCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return tunnel.DefaultHub().CallControl(cCtx, nodeUID, tunnel.CmdDataContainerRemove, tunnel.DataContainerRemoveRequest{
		ContainerName: containerName,
		VolumeName:    volumeName,
		RemoveVolume:  removeVolume,
	}, nil)
}

// continueProvisionNodeReadyAsync 在新建托管节点已先落盘后，于后台继续等待容器就绪并自动切换状态为 online。
func continueProvisionNodeReadyAsync(nodeID int64, nodeName, engineType, dsn, host string, port int, pwd string) {
	bgCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	var waitErr error
	if engineType == consts.DataEnginePG {
		waitErr = waitPGReady(bgCtx, dsn, false, 10*time.Minute)
	} else {
		waitErr = waitRedisReady(bgCtx, host, port, pwd, 10*time.Minute)
	}
	if waitErr != nil {
		g.Log().Warningf(bgCtx, "数据节点 %s(%d) 后台等待就绪失败: %v", nodeName, nodeID, waitErr)
		return
	}
	// 确认节点尚未被人工删除后再置为 online
	var fresh *entity.DataNodes
	if err := dao.DataNodes.Ctx(bgCtx).Where(do.DataNodes{Id: nodeID}).Scan(&fresh); err != nil || fresh == nil {
		return
	}
	if ver, memberVers := probeNodeVersionQuick(bgCtx, fresh); ver != "" || len(memberVers) > 0 {
		ex := parseNodeExtra(fresh.ExtraJson)
		if ver != "" {
			ex.EngineVersion = ver
		}
		if len(memberVers) > 0 {
			ex.MemberVersions = memberVers
		}
		_ = saveNodeExtra(bgCtx, nodeID, ex)
	}
	_, _ = dao.DataNodes.Ctx(bgCtx).Where(do.DataNodes{Id: nodeID}).Data(do.DataNodes{
		Status:      consts.NodeStatusOnline,
		LastCheckAt: gtime.Now(),
		LastError:   "",
	}).Update()
	InvalidateCache(nodeID)
	clusterbus.Publish(bgCtx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(nodeID, 10))
	g.Log().Infof(bgCtx, "数据节点 %s(%d) 后台初始化已就绪并自动置为在线", nodeName, nodeID)
}

// continuePGReplicaJoinAsync 用于大库或跨网慢链路场景：在同步窗口外继续等待从库完成全量基线拉取并自动并入只读流复制。
func continuePGReplicaJoinAsync(nodeID int64, nodeName, primaryDSN, host string, port int, readDSN string) {
	bgCtx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	if err := waitPGReady(bgCtx, readDSN, true, 15*time.Minute); err != nil {
		g.Log().Warningf(bgCtx, "数据节点 %s(%d) 后台等待从库 %s:%d 就绪失败: %v", nodeName, nodeID, host, port, err)
		return
	}

	var freshTarget *entity.DataNodes
	if err := dao.DataNodes.Ctx(bgCtx).Where(do.DataNodes{Id: nodeID}).Scan(&freshTarget); err != nil || freshTarget == nil {
		return
	}
	// 若期间已被管理员手动移除托管记录，不再自动并入
	extra := parseNodeExtra(freshTarget.ExtraJson)
	if findManagedMember(extra.ManagedMembers, net.JoinHostPort(host, strconv.Itoa(port))) == nil {
		return
	}
	msg, err := joinPGReplica(bgCtx, freshTarget, primaryDSN, host, port)
	if err != nil {
		g.Log().Warningf(bgCtx, "数据节点 %s(%d) 后台自动并入从库 %s:%d 失败: %v", nodeName, nodeID, host, port, err)
		return
	}
	InvalidateCache(nodeID)
	clusterbus.Publish(bgCtx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(nodeID, 10))
	g.Log().Infof(bgCtx, "数据节点 %s(%d) 后台从库自动并入完成: %s", nodeName, nodeID, msg)
}

// continueRedisMemberJoinAsync 在 Redis 新成员容器已落盘后于后台继续等待就绪并自动并入哨兵或分片集群。
func continueRedisMemberJoinAsync(nodeID int64, nodeName, mode, primaryDSN, pwd, host string, port, sentPort int, role string) {
	bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	if err := waitRedisReady(bgCtx, host, port, pwd, 5*time.Minute); err != nil {
		g.Log().Warningf(bgCtx, "Redis 节点 %s(%d) 后台等待新成员 %s:%d 就绪失败: %v", nodeName, nodeID, host, port, err)
		return
	}
	var freshTarget *entity.DataNodes
	if err := dao.DataNodes.Ctx(bgCtx).Where(do.DataNodes{Id: nodeID}).Scan(&freshTarget); err != nil || freshTarget == nil {
		return
	}
	extra := parseNodeExtra(freshTarget.ExtraJson)
	if findManagedMember(extra.ManagedMembers, net.JoinHostPort(host, strconv.Itoa(port))) == nil {
		return
	}
	var (
		msg string
		err error
	)
	if mode == consts.DataModeSentinel {
		time.Sleep(1500 * time.Millisecond)
		msg, err = joinRedisSentinelMember(bgCtx, freshTarget, primaryDSN, host, port, sentPort)
	} else {
		msg, err = joinRedisClusterMember(bgCtx, freshTarget, primaryDSN, host, port, role)
	}
	if err != nil {
		g.Log().Warningf(bgCtx, "Redis 节点 %s(%d) 后台自动并入成员 %s:%d 失败: %v", nodeName, nodeID, host, port, err)
		return
	}
	InvalidateCache(nodeID)
	clusterbus.Publish(bgCtx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(nodeID, 10))
	g.Log().Infof(bgCtx, "Redis 节点 %s(%d) 后台新成员自动并入完成: %s", nodeName, nodeID, msg)
}

func waitPGReady(ctx context.Context, dsn string, expectRecovery bool, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		pCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		db, err := sql.Open("postgres", dsn)
		if err == nil {
			var inRec bool
			err = db.QueryRowContext(pCtx, "SELECT pg_is_in_recovery()").Scan(&inRec)
			_ = db.Close()
			if err == nil && (!expectRecovery || inRec) {
				cancel()
				return nil
			}
		}
		cancel()
		if err != nil {
			lastErr = err
		}
		time.Sleep(1500 * time.Millisecond)
	}
	if lastErr != nil {
		return lastErr
	}
	return gerror.New("等待 PostgreSQL 就绪超时")
}

func waitRedisReady(ctx context.Context, host string, port int, pwd string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	var lastErr error
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		pCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		rc := redis.NewClient(&redis.Options{Addr: addr, Password: pwd})
		err := rc.Ping(pCtx).Err()
		_ = rc.Close()
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err
		time.Sleep(800 * time.Millisecond)
	}
	if lastErr != nil {
		return lastErr
	}
	return gerror.New("等待 Redis 就绪超时")
}

func saveNodeExtra(ctx context.Context, nodeID int64, extra nodeExtra) error {
	b, _ := json.Marshal(extra)
	_, err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: nodeID}).Data(do.DataNodes{
		ExtraJson: string(b),
	}).Update()
	return err
}

func upsertManagedMember(list []v1.ManagedMemberMeta, item v1.ManagedMemberMeta) []v1.ManagedMemberMeta {
	for i := range list {
		if strings.EqualFold(list[i].Addr, item.Addr) || (item.Role == "reader" && list[i].Role == "reader") {
			list[i] = item
			return list
		}
	}
	return append(list, item)
}

func generateRandomSecret(length int) string {
	const chars = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	buf := make([]byte, length)
	_, _ = rand.Read(buf)
	out := make([]byte, length)
	for i := range buf {
		out[i] = chars[int(buf[i])%len(chars)]
	}
	return string(out)
}

func sanitizeRedisPolicy(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "allkeys-lru", "volatile-lru", "allkeys-lfu", "volatile-lfu", "allkeys-random", "volatile-random", "volatile-ttl", "noeviction":
		return strings.ToLower(strings.TrimSpace(p))
	default:
		return "allkeys-lru"
	}
}

func sanitizePGSharedBuffers(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return "128MB"
	}
	// 仅允许数字+单位（MB/GB），杜绝命令注入
	for _, suffix := range []string{"MB", "GB"} {
		if strings.HasSuffix(s, suffix) {
			numPart := strings.TrimSuffix(s, suffix)
			if n, err := strconv.Atoi(numPart); err == nil && n > 0 && n <= 65536 {
				return strconv.Itoa(n) + suffix
			}
		}
	}
	return "128MB"
}
