package datapool

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/os/gtime"
	"github.com/redis/go-redis/v9"

	v1 "github.com/ayflying/fndeck/server/api/datapool/v1"
	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const maxProvisionTaskLogs = 120

var provisionExtraMu sync.Mutex

// newProvisionTask 构造初始化状态的异步创建/扩容任务快照，供接口秒级返回并立即在列表中展示。
func newProvisionTask(action, target, stage, firstLog string) *v1.DataNodeProvisionTask {
	now := time.Now()
	t := &v1.DataNodeProvisionTask{
		Action:    action,
		Target:    strings.TrimSpace(target),
		Status:    "running",
		Progress:  10,
		Stage:     strings.TrimSpace(stage),
		Logs:      []string{},
		StartedAt: now.Format(time.RFC3339),
	}
	if strings.TrimSpace(firstLog) != "" {
		appendProvisionLogLine(t, firstLog)
	}
	return t
}

func appendProvisionLogLine(task *v1.DataNodeProvisionTask, msg string) {
	if task == nil {
		return
	}
	clean := strings.TrimSpace(msg)
	if clean == "" {
		return
	}
	line := fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), clean)
	task.Logs = append(task.Logs, line)
	if len(task.Logs) > maxProvisionTaskLogs {
		task.Logs = task.Logs[len(task.Logs)-maxProvisionTaskLogs:]
	}
}

// updateProvisionProgress 以互斥安全的方式增量刷新 data_nodes.extra_json 中的 ProvisionTask，
// 并可选同步更新节点主状态与 last_error，确保控制台轮询实时看到每一步进度与日志。
func updateProvisionProgress(
	ctx context.Context,
	nodeID int64,
	progress int,
	stage string,
	logLine string,
	taskStatus string,
	taskErr string,
	nodeStatus string,
	lastError *string,
) (exists bool) {
	provisionExtraMu.Lock()
	defer provisionExtraMu.Unlock()

	var cur *entity.DataNodes
	if err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: nodeID}).Scan(&cur); err != nil || cur == nil {
		return false
	}
	extra := parseNodeExtra(cur.ExtraJson)
	if extra.ProvisionTask == nil {
		extra.ProvisionTask = &v1.DataNodeProvisionTask{
			Action:    "provision_node",
			Status:    "running",
			StartedAt: time.Now().Format(time.RFC3339),
		}
	}
	task := extra.ProvisionTask
	if progress > task.Progress {
		if progress > 100 {
			progress = 100
		}
		task.Progress = progress
	}
	if strings.TrimSpace(stage) != "" {
		task.Stage = strings.TrimSpace(stage)
	}
	if strings.TrimSpace(logLine) != "" {
		appendProvisionLogLine(task, logLine)
	}
	if taskStatus != "" {
		task.Status = taskStatus
		if taskStatus == "succeeded" || taskStatus == "failed" {
			task.FinishedAt = time.Now().Format(time.RFC3339)
			if taskStatus == "succeeded" {
				task.Progress = 100
				task.Error = ""
			}
		}
	}
	if taskErr != "" {
		task.Error = truncateStr(taskErr, 300)
	}
	_ = saveNodeExtra(ctx, nodeID, extra)

	patch := do.DataNodes{LastCheckAt: gtime.Now()}
	needPatch := false
	if nodeStatus != "" {
		patch.Status = nodeStatus
		needPatch = true
	}
	if lastError != nil {
		patch.LastError = *lastError
		needPatch = true
	}
	if needPatch {
		_, _ = dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: nodeID}).Data(patch).Update()
	}
	InvalidateCache(nodeID)
	clusterbus.Publish(ctx, clusterbus.TopicDataPoolInvalidate, strconv.FormatInt(nodeID, 10))
	return true
}

type asyncProvisionNodeJob struct {
	NodeID       int64
	NodeName     string
	EngineType   string
	Mode         string
	AgentUID     string
	AgentName    string
	MemberMeta   v1.ManagedMemberMeta
	PrimarySpec  tunnel.DataContainerSpec
	SentinelSpec *tunnel.DataContainerSpec
	DSN          string
	Password     string
	MasterName   string
}

// runProvisionNodeAsync 在后台异步完成新建托管 PG/Redis 容器拉起、就绪探测、版本采集与上线切换；
// 若中途节点被管理员删除，自动清理刚启动的宿主机容器与数据卷，绝不留孤儿资源。
func runProvisionNodeAsync(job asyncProvisionNodeJob) {
	release := acquireActiveProvision(job.NodeID)
	defer release()

	bgCtx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()

	failNode := func(stage, errMsg string) {
		shortErr := truncateStr(errMsg, 220)
		updateProvisionProgress(
			bgCtx, job.NodeID, 0, stage,
			fmt.Sprintf("创建失败：%s", shortErr),
			"failed", shortErr,
			consts.NodeStatusOffline, &shortErr,
		)
		g.Log().Warningf(bgCtx, "托管数据节点 %s(%d) 异步创建失败: %s", job.NodeName, job.NodeID, errMsg)
	}

	// 1. 拉取镜像并启动主数据容器
	if !updateProvisionProgress(
		bgCtx, job.NodeID, 20,
		fmt.Sprintf("正在算力节点「%s」拉取镜像并启动主容器...", job.AgentName),
		fmt.Sprintf("向算力节点「%s」(%s) 下发容器 %s（镜像 %s，端口 %d）",
			job.AgentName, job.AgentUID, job.MemberMeta.ContainerName, job.MemberMeta.Image, job.MemberMeta.Port),
		"", "", "", nil,
	) {
		return
	}
	if err := callAgentDataContainerUp(bgCtx, job.AgentUID, job.PrimarySpec); err != nil {
		failNode("启动主容器失败", err.Error())
		return
	}

	// 检查等待期间节点是否已被人工删除
	if !dataNodeStillExists(bgCtx, job.NodeID) {
		_ = cleanupManagedMemberContainers(context.Background(), job.MemberMeta, true)
		return
	}

	// 2. 若为 Redis Sentinel，再启动哨兵容器
	if job.SentinelSpec != nil {
		updateProvisionProgress(
			bgCtx, job.NodeID, 42,
			fmt.Sprintf("主容器已启动，正在启动哨兵容器 %s...", job.MemberMeta.SentinelContainer),
			fmt.Sprintf("主容器 %s 启动成功，继续下发哨兵容器 %s（端口 %d）",
				job.MemberMeta.ContainerName, job.MemberMeta.SentinelContainer, job.MemberMeta.SentinelPort),
			"", "", "", nil,
		)
		if err := callAgentDataContainerUp(bgCtx, job.AgentUID, *job.SentinelSpec); err != nil {
			_ = callAgentDataContainerRemove(context.Background(), job.AgentUID, job.MemberMeta.ContainerName, job.MemberMeta.VolumeName, true)
			failNode("启动哨兵容器失败（已自动回滚主容器）", err.Error())
			return
		}
		if !dataNodeStillExists(bgCtx, job.NodeID) {
			_ = cleanupManagedMemberContainers(context.Background(), job.MemberMeta, true)
			return
		}
	}

	// 3. 等待数据库引擎初始化并探测连通性（带周期进度日志）
	updateProvisionProgress(
		bgCtx, job.NodeID, 60,
		"容器已运行，正在等待数据库初始化就绪...",
		fmt.Sprintf("容器启动完成，开始探测 %s:%d 连通性...", job.MemberMeta.Host, job.MemberMeta.Port),
		"", "", "", nil,
	)
	var waitErr error
	onTick := func(elapsed time.Duration, lastErr error) {
		pct := 60 + int(elapsed.Seconds()/12)*5
		if pct > 82 {
			pct = 82
		}
		hint := "等待端口响应"
		if lastErr != nil {
			hint = truncateStr(lastErr.Error(), 90)
		}
		updateProvisionProgress(
			bgCtx, job.NodeID, pct,
			fmt.Sprintf("正在等待数据库初始化就绪（已耗时 %ds）...", int(elapsed.Seconds())),
			fmt.Sprintf("初始化探测中（%ds）：%s", int(elapsed.Seconds()), hint),
			"", "", "", nil,
		)
	}
	if job.EngineType == consts.DataEnginePG {
		waitErr = waitPGReadyWithProgress(bgCtx, job.DSN, false, 10*time.Minute, onTick)
	} else {
		waitErr = waitRedisReadyWithProgress(bgCtx, job.MemberMeta.Host, job.MemberMeta.Port, job.Password, 10*time.Minute, onTick)
	}
	if waitErr != nil {
		failNode("等待数据库就绪超时", waitErr.Error())
		return
	}

	if !dataNodeStillExists(bgCtx, job.NodeID) {
		_ = cleanupManagedMemberContainers(context.Background(), job.MemberMeta, true)
		return
	}

	// 4. 探测真实引擎版本并写回元数据
	updateProvisionProgress(
		bgCtx, job.NodeID, 88,
		"数据库已就绪，正在采集版本与集群信息...",
		"连通性探测通过，正在读取真实引擎版本号与状态...",
		"", "", "", nil,
	)
	if _, _, detectedVer, memberVers, pErr := ProbeConnectionWithVersion(bgCtx, job.EngineType, job.Mode, job.DSN, "", job.MasterName); pErr == nil && (detectedVer != "" || len(memberVers) > 0) {
		provisionExtraMu.Lock()
		var fresh *entity.DataNodes
		if dao.DataNodes.Ctx(bgCtx).Where(do.DataNodes{Id: job.NodeID}).Scan(&fresh) == nil && fresh != nil {
			ex := parseNodeExtra(fresh.ExtraJson)
			if detectedVer != "" {
				ex.EngineVersion = detectedVer
			}
			if len(memberVers) > 0 {
				ex.MemberVersions = memberVers
			}
			_ = saveNodeExtra(bgCtx, job.NodeID, ex)
		}
		provisionExtraMu.Unlock()
	}

	emptyErr := ""
	updateProvisionProgress(
		bgCtx, job.NodeID, 100,
		"创建完成，节点已上线",
		fmt.Sprintf("节点「%s」初始化完成并已置为在线（%s）", job.NodeName, job.MemberMeta.Addr),
		"succeeded", "",
		consts.NodeStatusOnline, &emptyErr,
	)
	g.Log().Infof(bgCtx, "托管数据节点 %s(%d) 异步部署完成并已在线", job.NodeName, job.NodeID)
}

type asyncProvisionMemberJob struct {
	NodeID          int64
	NodeName        string
	EngineType      string
	Mode            string
	AgentUID        string
	AgentName       string
	PrimaryDSN      string
	Password        string
	MasterName      string
	SentinelAddrs   []string
	MemberMeta      v1.ManagedMemberMeta
	PrimarySpec     *tunnel.DataContainerSpec
	PGReadDSN       string
	NeedResolveSent bool // Redis Sentinel 在后台自动解析当前 Master 并启动数据+哨兵双容器
}

// runProvisionMemberAsync 在后台异步完成 PG 从库 / Redis 哨兵 / Redis 分片成员的容器部署、同步等待与集群并入。
func runProvisionMemberAsync(job asyncProvisionMemberJob) {
	release := acquireActiveProvision(job.NodeID)
	defer release()

	timeout := 10 * time.Minute
	if job.EngineType == consts.DataEnginePG {
		timeout = 15 * time.Minute
	}
	bgCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	failMember := func(stage, errMsg string) {
		shortErr := truncateStr(errMsg, 220)
		updateProvisionProgress(
			bgCtx, job.NodeID, 0, stage,
			fmt.Sprintf("成员 %s 扩容失败：%s", job.MemberMeta.Addr, shortErr),
			"failed", shortErr, "", nil,
		)
		g.Log().Warningf(bgCtx, "数据节点 %s(%d) 异步扩容成员 %s 失败: %s", job.NodeName, job.NodeID, job.MemberMeta.Addr, errMsg)
	}

	memberStillTracked := func() bool {
		var cur *entity.DataNodes
		if err := dao.DataNodes.Ctx(bgCtx).Where(do.DataNodes{Id: job.NodeID}).Scan(&cur); err != nil || cur == nil {
			return false
		}
		ex := parseNodeExtra(cur.ExtraJson)
		return findManagedMember(ex.ManagedMembers, job.MemberMeta.Addr) != nil
	}

	// 1. 拉取镜像并启动新成员容器
	if !memberStillTracked() {
		return
	}
	if job.NeedResolveSent {
		updateProvisionProgress(
			bgCtx, job.NodeID, 20,
			"正在探测哨兵集群当前主节点...",
			fmt.Sprintf("向哨兵集群解析 Master(%s) 实时地址...", job.MasterName),
			"", "", "", nil,
		)
		primaryHost, primaryPort, mErr := resolveSentinelCurrentMaster(bgCtx, job.SentinelAddrs, job.MasterName)
		if mErr != nil {
			failMember("解析哨兵主节点失败", mErr.Error())
			return
		}
		dataSpec := buildManagedRedisSpec(consts.DataModeSentinel, job.MemberMeta, job.Password, primaryHost, primaryPort)
		dataSpec.CreateOnly = true
		updateProvisionProgress(
			bgCtx, job.NodeID, 30,
			fmt.Sprintf("正在算力节点「%s」启动 Redis 从库容器...", job.AgentName),
			fmt.Sprintf("当前主节点为 %s:%d，正在下发从库容器 %s（镜像 %s，端口 %d）",
				primaryHost, primaryPort, job.MemberMeta.ContainerName, job.MemberMeta.Image, job.MemberMeta.Port),
			"", "", "", nil,
		)
		if err := callAgentDataContainerUp(bgCtx, job.AgentUID, dataSpec); err != nil {
			failMember("启动 Redis 从库容器失败", err.Error())
			return
		}
		if !memberStillTracked() {
			_ = cleanupManagedMemberContainers(context.Background(), job.MemberMeta, true)
			return
		}
		sentSpec := buildManagedRedisSentinelSpec(job.MemberMeta, job.Password, job.MasterName, primaryHost, primaryPort)
		sentSpec.CreateOnly = true
		updateProvisionProgress(
			bgCtx, job.NodeID, 45,
			fmt.Sprintf("正在启动哨兵容器 %s...", job.MemberMeta.SentinelContainer),
			fmt.Sprintf("从库容器启动成功，继续下发哨兵容器 %s（端口 %d）",
				job.MemberMeta.SentinelContainer, job.MemberMeta.SentinelPort),
			"", "", "", nil,
		)
		if err := callAgentDataContainerUp(bgCtx, job.AgentUID, sentSpec); err != nil {
			_ = cleanupManagedMemberContainers(context.Background(), job.MemberMeta, true)
			failMember("启动哨兵容器失败（已自动清理从库容器）", err.Error())
			return
		}
	} else if job.PrimarySpec != nil {
		updateProvisionProgress(
			bgCtx, job.NodeID, 25,
			fmt.Sprintf("正在算力节点「%s」拉取镜像并启动成员容器...", job.AgentName),
			fmt.Sprintf("向算力节点「%s」(%s) 下发成员容器 %s（镜像 %s，端口 %d）",
				job.AgentName, job.AgentUID, job.MemberMeta.ContainerName, job.MemberMeta.Image, job.MemberMeta.Port),
			"", "", "", nil,
		)
		if err := callAgentDataContainerUp(bgCtx, job.AgentUID, *job.PrimarySpec); err != nil {
			failMember("启动成员容器失败", err.Error())
			return
		}
	}

	if !memberStillTracked() {
		_ = cleanupManagedMemberContainers(context.Background(), job.MemberMeta, true)
		return
	}

	// 2. 等待新成员就绪（PG 含全量基线拉取 + 恢复模式校验）
	waitLabel := "容器已启动，正在等待成员服务就绪..."
	if job.EngineType == consts.DataEnginePG {
		waitLabel = "从库容器已启动，正在拉取主库全量基线并进入流复制..."
	}
	updateProvisionProgress(
		bgCtx, job.NodeID, 55,
		waitLabel,
		fmt.Sprintf("成员容器 %s 已运行，开始探测 %s 就绪状态...", job.MemberMeta.ContainerName, job.MemberMeta.Addr),
		"", "", "", nil,
	)

	onTick := func(elapsed time.Duration, lastErr error) {
		pct := 55 + int(elapsed.Seconds()/15)*4
		if pct > 78 {
			pct = 78
		}
		hint := "等待服务就绪"
		if lastErr != nil {
			hint = truncateStr(lastErr.Error(), 90)
		}
		updateProvisionProgress(
			bgCtx, job.NodeID, pct,
			fmt.Sprintf("正在同步并等待成员就绪（已耗时 %ds）...", int(elapsed.Seconds())),
			fmt.Sprintf("同步探测中（%ds）：%s", int(elapsed.Seconds()), hint),
			"", "", "", nil,
		)
	}

	var waitErr error
	if job.EngineType == consts.DataEnginePG {
		waitErr = waitPGReadyWithProgress(bgCtx, job.PGReadDSN, true, 14*time.Minute, onTick)
	} else {
		waitErr = waitRedisReadyWithProgress(bgCtx, job.MemberMeta.Host, job.MemberMeta.Port, job.Password, 8*time.Minute, onTick)
	}
	if waitErr != nil {
		failMember("等待新成员就绪超时", waitErr.Error())
		return
	}

	if !memberStillTracked() {
		_ = cleanupManagedMemberContainers(context.Background(), job.MemberMeta, true)
		return
	}

	// 3. 自动执行集群并入
	updateProvisionProgress(
		bgCtx, job.NodeID, 85,
		"成员已就绪，正在执行集群并入...",
		fmt.Sprintf("成员 %s 已响应，开始执行集群并入与连接串更新...", job.MemberMeta.Addr),
		"", "", "", nil,
	)
	var freshTarget *entity.DataNodes
	if err := dao.DataNodes.Ctx(bgCtx).Where(do.DataNodes{Id: job.NodeID}).Scan(&freshTarget); err != nil || freshTarget == nil {
		return
	}

	var (
		joinMsg string
		joinErr error
	)
	switch {
	case job.EngineType == consts.DataEnginePG:
		joinMsg, joinErr = joinPGReplica(bgCtx, freshTarget, job.PrimaryDSN, job.MemberMeta.Host, job.MemberMeta.Port)
	case job.Mode == consts.DataModeSentinel:
		time.Sleep(1500 * time.Millisecond)
		joinMsg, joinErr = joinRedisSentinelMember(bgCtx, freshTarget, job.PrimaryDSN, job.MemberMeta.Host, job.MemberMeta.Port, job.MemberMeta.SentinelPort)
	default:
		joinMsg, joinErr = joinRedisClusterMember(bgCtx, freshTarget, job.PrimaryDSN, job.MemberMeta.Host, job.MemberMeta.Port, job.MemberMeta.Role)
	}
	if joinErr != nil {
		failMember("集群并入失败", joinErr.Error())
		return
	}

	updateProvisionProgress(
		bgCtx, job.NodeID, 100,
		"扩容完成，新成员已并入集群",
		fmt.Sprintf("新成员 %s 并入完成：%s", job.MemberMeta.Addr, joinMsg),
		"succeeded", "", "", nil,
	)
	g.Log().Infof(bgCtx, "数据节点 %s(%d) 异步扩容成员 %s 完成: %s", job.NodeName, job.NodeID, job.MemberMeta.Addr, joinMsg)
}

func dataNodeStillExists(ctx context.Context, nodeID int64) bool {
	var n *entity.DataNodes
	err := dao.DataNodes.Ctx(ctx).Fields(dao.DataNodes.Columns().Id).Where(do.DataNodes{Id: nodeID}).Scan(&n)
	return err == nil && n != nil
}

func waitPGReadyWithProgress(
	ctx context.Context,
	dsn string,
	expectRecovery bool,
	timeout time.Duration,
	onTick func(elapsed time.Duration, lastErr error),
) error {
	start := time.Now()
	deadline := start.Add(timeout)
	lastTick := start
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
			if err == nil && expectRecovery && !inRec {
				err = gerror.New("实例尚未进入只读恢复模式")
			}
		}
		cancel()
		if err != nil {
			lastErr = err
		}
		if onTick != nil && time.Since(lastTick) >= 12*time.Second {
			lastTick = time.Now()
			onTick(time.Since(start), lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(1500 * time.Millisecond):
		}
	}
	if lastErr != nil {
		return lastErr
	}
	return gerror.New("等待 PostgreSQL 就绪超时")
}

func waitRedisReadyWithProgress(
	ctx context.Context,
	host string,
	port int,
	pwd string,
	timeout time.Duration,
	onTick func(elapsed time.Duration, lastErr error),
) error {
	start := time.Now()
	deadline := start.Add(timeout)
	lastTick := start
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
		if onTick != nil && time.Since(lastTick) >= 12*time.Second {
			lastTick = time.Now()
			onTick(time.Since(start), lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(800 * time.Millisecond):
		}
	}
	if lastErr != nil {
		return lastErr
	}
	return gerror.New("等待 Redis 就绪超时")
}
