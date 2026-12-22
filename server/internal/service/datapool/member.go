package datapool

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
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
	"github.com/ayflying/fndeck/server/internal/service/clusterbus"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

var (
	memberHostRe  = regexp.MustCompile(`^[A-Za-z0-9.\-:\[\]]+$`)
	memberSlugRe  = regexp.MustCompile(`[^a-z0-9_-]+`)
	pgDBSlugClean = regexp.MustCompile(`[^a-z0-9_-]+`)
)

// MemberCompose 基于已有 PG 主库或 Redis 集群自动复用密码与主节点配置，
// 生成可直接粘贴到新机器启动的 docker-compose.yml，免去用户手填已有凭据与连接串。
func (s *Service) MemberCompose(ctx context.Context, req *v1.MemberComposeReq) (*v1.MemberComposeRes, error) {
	if _, err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	host, err := sanitizeMemberHost(req.Host)
	if err != nil {
		return nil, err
	}
	target, _, plainDSN, err := loadNodeForExpansion(ctx, req.Id)
	if err != nil {
		return nil, err
	}

	switch target.EngineType {
	case consts.DataEnginePG:
		return buildPGReplicaCompose(target, plainDSN, host, req.Port, req.MemberName, req.PrimaryReplHost)
	case consts.DataEngineRedis:
		switch target.Mode {
		case consts.DataModeSentinel:
			return buildRedisSentinelMemberCompose(ctx, target, plainDSN, host, req.Port, req.SentinelPort, req.MaxMemoryMb, req.MemberName)
		case consts.DataModeCluster:
			return buildRedisClusterMemberCompose(target, plainDSN, host, req.Port, req.Role, req.MaxMemoryMb, req.MemberName)
		default:
			return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "单机模式 Redis 无需扩容集群成员；如需高可用或分片请新建哨兵/集群节点，或同池新增独立单机节点")
		}
	default:
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "不支持的数据节点引擎类型")
	}
}

// JoinMember 实时探测新部署的集群成员，完成必要的集群握手/分槽/副本挂载，
// 并自动复用原集群密码将新成员地址并入该数据节点的加密连接串中。
func (s *Service) JoinMember(ctx context.Context, req *v1.JoinMemberReq) (*v1.JoinMemberRes, error) {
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

	var msg string
	switch target.EngineType {
	case consts.DataEnginePG:
		msg, err = joinPGReplica(ctx, target, plainDSN, host, req.Port)
	case consts.DataEngineRedis:
		switch target.Mode {
		case consts.DataModeSentinel:
			msg, err = joinRedisSentinelMember(ctx, target, plainDSN, host, req.Port, req.SentinelPort)
		case consts.DataModeCluster:
			msg, err = joinRedisClusterMember(ctx, target, plainDSN, host, req.Port, req.Role)
		default:
			return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "单机模式 Redis 不支持追加集群成员")
		}
	default:
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "不支持的数据节点引擎类型")
	}
	if err != nil {
		return nil, err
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

	audit.Record(ctx, "datanode.join_member", "data_node", target.Name, map[string]any{
		"node_id":     target.Id,
		"engine_type": target.EngineType,
		"mode":        target.Mode,
		"member_addr": net.JoinHostPort(host, strconv.Itoa(req.Port)),
		"role":        req.Role,
	})
	return &v1.JoinMemberRes{
		Ok:      true,
		Message: msg,
		Node:    toDataNodeItem(refreshed, pool.Slug, bound),
	}, nil
}

func loadNodeForExpansion(ctx context.Context, nodeID int64) (*entity.DataNodes, *entity.DataPools, string, error) {
	var target *entity.DataNodes
	if err := dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: nodeID}).Scan(&target); err != nil || target == nil {
		return nil, nil, "", gerror.NewCode(gcode.CodeNotFound, "目标数据节点不存在")
	}
	var pool *entity.DataPools
	if err := dao.DataPools.Ctx(ctx).Where(do.DataPools{Id: target.PoolId}).Scan(&pool); err != nil || pool == nil {
		return nil, nil, "", gerror.NewCode(gcode.CodeNotFound, "归属数据池不存在")
	}
	plainDSN, err := crypto.DecryptSecret(target.DsnCipher)
	if err != nil || strings.TrimSpace(plainDSN) == "" {
		return nil, nil, "", gerror.NewCode(gcode.CodeInternalError, "解密原数据节点连接串失败")
	}
	return target, pool, strings.TrimSpace(plainDSN), nil
}

// ---------- PostgreSQL 只读流复制从库 ----------

type parsedPGDSN struct {
	Host     string
	Port     int
	User     string
	Password string
	DBName   string
	SSLMode  string
}

func parsePGConnectionDSN(raw string) (*parsedPGDSN, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "主库 PostgreSQL 连接串格式无法解析，需为标准 postgres:// URI")
	}
	host := u.Hostname()
	port := 5432
	if p := u.Port(); p != "" {
		if n, convErr := strconv.Atoi(p); convErr == nil && n > 0 {
			port = n
		}
	}
	user := "postgres"
	password := ""
	if u.User != nil {
		if name := u.User.Username(); name != "" {
			user = name
		}
		password, _ = u.User.Password()
	}
	dbName := strings.Trim(u.Path, "/")
	if dbName == "" {
		dbName = "postgres"
	}
	sslMode := u.Query().Get("sslmode")
	if sslMode == "" {
		sslMode = "disable"
	}
	return &parsedPGDSN{
		Host:     host,
		Port:     port,
		User:     user,
		Password: password,
		DBName:   dbName,
		SSLMode:  sslMode,
	}, nil
}

func buildPGReplicaCompose(target *entity.DataNodes, primaryDSN, newHost string, port int, memberName, primaryReplHost string) (*v1.MemberComposeRes, error) {
	pg, err := parsePGConnectionDSN(primaryDSN)
	if err != nil {
		return nil, err
	}
	replPG, err := applyPGPrimaryReplHost(pg, primaryReplHost)
	if err != nil {
		return nil, err
	}
	if port <= 0 {
		port = 5436
	}
	defaultSvc := "fndeck-" + safePGDBSlug(pg.DBName) + "-replica"
	svcName := safeMemberServiceName(memberName, defaultSvc)
	if !strings.HasPrefix(svcName, "fndeck-") {
		svcName = "fndeck-" + svcName
	}
	volName := strings.ReplaceAll(svcName, "-", "_") + "_data"
	pgImage := defaultPGImage
	if target != nil {
		extra := parseNodeExtra(target.ExtraJson)
		for _, mm := range extra.ManagedMembers {
			if mm.Role == "writer" && strings.TrimSpace(mm.Image) != "" {
				pgImage = strings.TrimSpace(mm.Image)
				break
			}
		}
	}
	mountPath, dataDir := pgImageLayout(pgImage)

	// 首次启动或数据目录不完整（缺少 postgresql.conf 或 standby.signal）时自动清空残缺文件，
	// 用 pg_basebackup 拉取主库全量快照并生成 standby.signal / primary_conninfo。
	// 全程使用绝对路径与显式参数（不依赖 $/$$ 环境变量展开），避免不同 Compose 面板转义差异导致路径错乱。
	envLines := []string{
		"    environment:",
		"      TZ: Asia/Shanghai",
		fmt.Sprintf("      PGPASSWORD: \"%s\"", escapeYAMLQuoted(replPG.Password)),
	}
	if mountPath == "/var/lib/postgresql" {
		envLines = append(envLines, fmt.Sprintf("      PGDATA: %s", dataDir))
	}
	composeLines := []string{
		"services:",
		fmt.Sprintf("  %s:", svcName),
		fmt.Sprintf("    image: %s", pgImage),
		fmt.Sprintf("    container_name: %s", svcName),
		"    restart: unless-stopped",
		"    ports:",
		fmt.Sprintf("      - \"%d:5432\"", port),
	}
	composeLines = append(composeLines, envLines...)
	composeLines = append(composeLines,
		"    entrypoint:",
		"      - /bin/sh",
		"      - -c",
		"      - |",
		"        set -e",
		fmt.Sprintf("        mkdir -p %s", dataDir),
		fmt.Sprintf("        chown -R postgres:postgres %s", dataDir),
		fmt.Sprintf("        chmod 700 %s", dataDir),
		fmt.Sprintf("        if [ ! -s %s/postgresql.conf ] || [ ! -f %s/standby.signal ]; then", dataDir, dataDir),
		fmt.Sprintf("          find %s -mindepth 1 -delete", dataDir),
		fmt.Sprintf("          su-exec postgres pg_basebackup -h %s -p %d -U %s -D %s -Fp --compress=server-gzip -Xs -c fast -P -R", replPG.Host, replPG.Port, replPG.User, dataDir),
		"        fi",
		"        exec docker-entrypoint.sh postgres -c hot_standby=on",
		"    volumes:",
		fmt.Sprintf("      - %s:%s", volName, mountPath),
		"    healthcheck:",
		fmt.Sprintf("      test: [\"CMD-SHELL\", \"pg_isready -U %s -d %s\"]", replPG.User, replPG.DBName),
		"      interval: 5s",
		"      timeout: 3s",
		"      retries: 15",
		"",
		"volumes:",
		fmt.Sprintf("  %s:", volName),
	)
	compose := strings.Join(composeLines, "\n")

	preview := fmt.Sprintf("%s:%d/%s", newHost, port, pg.DBName)
	return &v1.MemberComposeRes{
		ComposeYaml:   compose,
		Label:         fmt.Sprintf("PostgreSQL 只读从库编排（跟随主库 %s:%d）", replPG.Host, replPG.Port),
		Summary:       fmt.Sprintf("已自动复用主库 %s:%d 的账号密码。启动后将自动拉取基线并流复制，点击下方「测试并并入集群」即可开启读写分离。", replPG.Host, replPG.Port),
		PreviewAddr:   preview,
		EffectivePort: port,
	}, nil
}

// applyPGPrimaryReplHost 解析可选的主库复制直连地址（支持纯 IP/域名或 host:port）；
// 留空时沿用主库接入地址，仅替换从库 pg_basebackup 与 WAL 流复制连接的主库地址，不影响 Hub 对外访问入口。
func applyPGPrimaryReplHost(pg *parsedPGDSN, raw string) (*parsedPGDSN, error) {
	if pg == nil {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "主库连接信息为空")
	}
	cp := *pg
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return &cp, nil
	}
	replHost := trimmed
	replPort := cp.Port
	if h, pStr, splitErr := net.SplitHostPort(trimmed); splitErr == nil {
		replHost = h
		p, pErr := strconv.Atoi(strings.TrimSpace(pStr))
		if pErr != nil || p < 1 || p > 65535 {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "主库复制直连端口必须在 1-65535 之间")
		}
		replPort = p
	}
	cleanHost, err := sanitizeMemberHost(replHost)
	if err != nil {
		return nil, gerror.Wrap(err, "主库复制内网 IP 格式不合法")
	}
	cp.Host = cleanHost
	cp.Port = replPort
	return &cp, nil
}

func joinPGReplica(ctx context.Context, target *entity.DataNodes, primaryDSN, newHost string, port int) (string, error) {
	pg, err := parsePGConnectionDSN(primaryDSN)
	if err != nil {
		return "", err
	}
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(pg.User, pg.Password),
		Host:   net.JoinHostPort(newHost, strconv.Itoa(port)),
		Path:   "/" + pg.DBName,
	}
	q := u.Query()
	q.Set("sslmode", pg.SSLMode)
	u.RawQuery = q.Encode()
	readDSN := u.String()

	pCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	db, err := sql.Open("postgres", readDSN)
	if err != nil {
		return "", gerror.Wrap(err, "初始化只读从库连接失败")
	}
	defer db.Close()

	var inRecovery bool
	if err = db.QueryRowContext(pCtx, "SELECT pg_is_in_recovery()").Scan(&inRecovery); err != nil {
		return "", gerror.Wrap(err, "只读从库连通性探测失败，请确认容器已启动且端口放行")
	}
	if !inRecovery {
		return "", gerror.NewCode(gcode.CodeBusinessValidationFailed, "目标 PG 已连通但当前不处于只读流复制状态（pg_is_in_recovery=false），请确认使用了上方从库编排启动")
	}

	readCipher, err := crypto.EncryptSecret(readDSN)
	if err != nil {
		return "", gerror.Wrap(err, "加密只读副本连接串失败")
	}
	if _, err = dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: target.Id}).Data(do.DataNodes{
		Mode:          consts.DataModePrimaryReplica,
		ReadDsnCipher: readCipher,
		Status:        consts.NodeStatusOnline,
		LastCheckAt:   gtime.Now(),
		LastError:     "",
	}).Update(); err != nil {
		return "", gerror.Wrap(err, "写入只读副本配置失败")
	}
	return fmt.Sprintf("只读从库 %s:%d 流复制校验通过，已自动升级为读写分离模式", newHost, port), nil
}

// ---------- Redis Sentinel 主从 + 哨兵成员 ----------

func resolveSentinelCurrentMaster(ctx context.Context, sentinelAddrs []string, masterName string) (string, int, error) {
	if strings.TrimSpace(masterName) == "" {
		masterName = "mymaster"
	}
	var lastErr error
	for _, addr := range sentinelAddrs {
		cCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		sc := redis.NewSentinelClient(&redis.Options{Addr: addr})
		res, err := sc.GetMasterAddrByName(cCtx, masterName).Result()
		_ = sc.Close()
		cancel()
		if err == nil && len(res) == 2 {
			p, pErr := strconv.Atoi(res[1])
			if pErr == nil && p > 0 && res[0] != "" {
				return res[0], p, nil
			}
		}
		if err != nil {
			lastErr = err
		}
	}
	if lastErr != nil {
		return "", 0, gerror.Wrapf(lastErr, "无法从现有哨兵查询主库 %q 地址，请先确认首个哨兵节点在线", masterName)
	}
	return "", 0, gerror.NewCodef(gcode.CodeBusinessValidationFailed, "现有哨兵未返回主库 %q 地址", masterName)
}

func buildRedisSentinelMemberCompose(ctx context.Context, target *entity.DataNodes, rawDSN, newHost string, port, sentinelPort, maxMem int, memberName string) (*v1.MemberComposeRes, error) {
	extra := parseNodeExtra(target.ExtraJson)
	masterName := strings.TrimSpace(extra.MasterName)
	if masterName == "" {
		masterName = "mymaster"
	}
	opts, err := redisclient.ParseUniversalOptions(rawDSN, masterName)
	if err != nil {
		return nil, err
	}
	primaryHost, primaryPort, err := resolveSentinelCurrentMaster(ctx, opts.Addrs, masterName)
	if err != nil {
		return nil, err
	}
	if port <= 0 {
		port = 6380
	}
	if sentinelPort <= 0 {
		sentinelPort = 26380
	}
	if maxMem < 64 {
		maxMem = 512
	}
	svcBase := safeMemberServiceName(memberName, target.Name+"-node")
	redisSvc := svcBase
	sentinelSvc := svcBase + "-sentinel"
	redisVol := "fndeck_" + strings.ReplaceAll(redisSvc, "-", "_") + "_data"
	sentinelVol := "fndeck_" + strings.ReplaceAll(sentinelSvc, "-", "_") + "_data"

	redisCmd := []string{
		"      - redis-server",
		fmt.Sprintf("      - --port"),
		fmt.Sprintf("      - \"%d\"", port),
		"      - --replicaof",
		fmt.Sprintf("      - \"%s\"", primaryHost),
		fmt.Sprintf("      - \"%d\"", primaryPort),
		"      - --replica-announce-ip",
		fmt.Sprintf("      - \"%s\"", newHost),
		"      - --replica-announce-port",
		fmt.Sprintf("      - \"%d\"", port),
		"      - --appendonly",
		"      - \"yes\"",
		"      - --maxmemory",
		fmt.Sprintf("      - \"%dmb\"", maxMem),
		"      - --maxmemory-policy",
		"      - allkeys-lru",
	}
	healthCmd := fmt.Sprintf("[\"CMD\", \"redis-cli\", \"-p\", \"%d\", \"ping\"]", port)
	authLine := ""
	if opts.Password != "" {
		redisCmd = append(redisCmd,
			"      - --requirepass",
			fmt.Sprintf("      - \"%s\"", escapeYAMLQuoted(opts.Password)),
			"      - --masterauth",
			fmt.Sprintf("      - \"%s\"", escapeYAMLQuoted(opts.Password)),
		)
		healthCmd = fmt.Sprintf("[\"CMD\", \"redis-cli\", \"-p\", \"%d\", \"-a\", \"%s\", \"ping\"]", port, escapeYAMLQuoted(opts.Password))
		authLine = fmt.Sprintf("          echo \"sentinel auth-pass %s %s\" >> /data/sentinel.conf", masterName, escapeShellDoubleQuote(opts.Password))
	}

	lines := []string{
		"services:",
		fmt.Sprintf("  %s:", redisSvc),
		"    image: redis:8-alpine",
		fmt.Sprintf("    container_name: fndeck-%s", redisSvc),
		"    restart: unless-stopped",
		"    ports:",
		fmt.Sprintf("      - \"%d:%d\"", port, port),
		"    command:",
	}
	lines = append(lines, redisCmd...)
	lines = append(lines,
		"    volumes:",
		fmt.Sprintf("      - %s:/data", redisVol),
		"    healthcheck:",
		fmt.Sprintf("      test: %s", healthCmd),
		"      interval: 5s",
		"      timeout: 3s",
		"      retries: 15",
		"",
		fmt.Sprintf("  %s:", sentinelSvc),
		"    image: redis:8-alpine",
		fmt.Sprintf("    container_name: fndeck-%s", sentinelSvc),
		"    restart: unless-stopped",
		"    ports:",
		fmt.Sprintf("      - \"%d:%d\"", sentinelPort, sentinelPort),
		"    command:",
		"      - /bin/sh",
		"      - -c",
		"      - |",
		"        if [ ! -f /data/sentinel.conf ]; then",
		fmt.Sprintf("          echo \"port %d\" > /data/sentinel.conf", sentinelPort),
		fmt.Sprintf("          echo \"sentinel announce-ip %s\" >> /data/sentinel.conf", newHost),
		fmt.Sprintf("          echo \"sentinel announce-port %d\" >> /data/sentinel.conf", sentinelPort),
		fmt.Sprintf("          echo \"sentinel monitor %s %s %d 2\" >> /data/sentinel.conf", masterName, primaryHost, primaryPort),
	)
	if authLine != "" {
		lines = append(lines, authLine)
	}
	lines = append(lines,
		fmt.Sprintf("          echo \"sentinel down-after-milliseconds %s 5000\" >> /data/sentinel.conf", masterName),
		fmt.Sprintf("          echo \"sentinel failover-timeout %s 15000\" >> /data/sentinel.conf", masterName),
		fmt.Sprintf("          echo \"sentinel parallel-syncs %s 1\" >> /data/sentinel.conf", masterName),
		"        fi",
		"        exec redis-sentinel /data/sentinel.conf",
		"    volumes:",
		fmt.Sprintf("      - %s:/data", sentinelVol),
		"",
		"volumes:",
		fmt.Sprintf("  %s:", redisVol),
		fmt.Sprintf("  %s:", sentinelVol),
	)

	return &v1.MemberComposeRes{
		ComposeYaml:           strings.Join(lines, "\n"),
		Label:                 fmt.Sprintf("Redis 从库 + 哨兵成员编排（跟随主库 %s:%d）", primaryHost, primaryPort),
		Summary:               fmt.Sprintf("已自动复用集群密码与主库 %s:%d，同时附带哨兵端口 %d。启动后点击「测试并并入集群」即可自动追加到哨兵列表中。", primaryHost, primaryPort, sentinelPort),
		PreviewAddr:           fmt.Sprintf("从库 %s:%d / 哨兵 %s:%d", newHost, port, newHost, sentinelPort),
		EffectivePort:         port,
		EffectiveSentinelPort: sentinelPort,
	}, nil
}

func joinRedisSentinelMember(ctx context.Context, target *entity.DataNodes, rawDSN, newHost string, port, sentinelPort int) (string, error) {
	if sentinelPort <= 0 {
		sentinelPort = 26380
	}
	extra := parseNodeExtra(target.ExtraJson)
	masterName := strings.TrimSpace(extra.MasterName)
	if masterName == "" {
		masterName = "mymaster"
	}
	opts, err := redisclient.ParseUniversalOptions(rawDSN, masterName)
	if err != nil {
		return "", err
	}

	pCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	// 1. 探测新从库连通性与复制状态
	replicaAddr := net.JoinHostPort(newHost, strconv.Itoa(port))
	rc := redis.NewClient(&redis.Options{
		Addr:     replicaAddr,
		Username: opts.Username,
		Password: opts.Password,
	})
	defer rc.Close()
	if err = rc.Ping(pCtx).Err(); err != nil {
		return "", gerror.Wrapf(err, "新从库 %s 连通性探测失败", replicaAddr)
	}
	replInfo, _ := rc.Info(pCtx, "replication").Result()
	linkUp := strings.Contains(replInfo, "master_link_status:up")

	// 2. 探测新哨兵连通性并确认已监控同一个 masterName
	sentinelAddr := net.JoinHostPort(newHost, strconv.Itoa(sentinelPort))
	sc := redis.NewSentinelClient(&redis.Options{Addr: sentinelAddr})
	defer sc.Close()
	masterAddr, err := sc.GetMasterAddrByName(pCtx, masterName).Result()
	if err != nil || len(masterAddr) < 2 {
		return "", gerror.Wrapf(err, "新哨兵 %s 未就绪或未监控主库 %q，请检查哨兵端口是否放行", sentinelAddr, masterName)
	}

	// 3. 自动追加新哨兵地址到原加密连接串并持久化
	newItem := formatRedisMemberURI(opts.Username, opts.Password, newHost, sentinelPort, opts.TLSConfig != nil)
	mergedDSN, total := appendUniqueRedisDSN(rawDSN, newItem, false)
	if err = saveExpandedRedisDSN(ctx, target.Id, mergedDSN); err != nil {
		return "", err
	}

	syncNote := "主从同步已建立"
	if !linkUp {
		syncNote = "从库已连通（正在同步主库数据）"
	}
	return fmt.Sprintf("哨兵 %s 与从库 %s 已并入集群（共 %d 个哨兵，%s，当前主库 %s:%s）",
		sentinelAddr, replicaAddr, total, syncNote, masterAddr[0], masterAddr[1]), nil
}

// ---------- Redis Cluster 分片集群成员 ----------

func buildRedisClusterMemberCompose(target *entity.DataNodes, rawDSN, newHost string, port int, role string, maxMem int, memberName string) (*v1.MemberComposeRes, error) {
	opts, err := redisclient.ParseUniversalOptions(rawDSN, "")
	if err != nil {
		return nil, err
	}
	if port <= 0 {
		port = 6380
	}
	if port > 55535 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "Redis Cluster 端口需 <= 55535，以便自动映射 +10000 集群总线端口")
	}
	busPort := port + 10000
	if maxMem < 64 {
		maxMem = 512
	}
	roleLabel := "主分片"
	if role == "replica" {
		roleLabel = "从副本"
	}
	svcName := safeMemberServiceName(memberName, fmt.Sprintf("%s-n%d", target.Name, len(opts.Addrs)+1))
	volName := "fndeck_" + strings.ReplaceAll(svcName, "-", "_") + "_data"

	cmdLines := []string{
		"      - redis-server",
		"      - --port",
		fmt.Sprintf("      - \"%d\"", port),
		"      - --cluster-enabled",
		"      - \"yes\"",
		"      - --cluster-config-file",
		"      - /data/nodes.conf",
		"      - --cluster-node-timeout",
		"      - \"5000\"",
		"      - --cluster-announce-ip",
		fmt.Sprintf("      - \"%s\"", newHost),
		"      - --cluster-announce-port",
		fmt.Sprintf("      - \"%d\"", port),
		"      - --cluster-announce-bus-port",
		fmt.Sprintf("      - \"%d\"", busPort),
		"      - --appendonly",
		"      - \"yes\"",
		"      - --maxmemory",
		fmt.Sprintf("      - \"%dmb\"", maxMem),
		"      - --maxmemory-policy",
		"      - allkeys-lru",
	}
	healthCmd := fmt.Sprintf("[\"CMD\", \"redis-cli\", \"-p\", \"%d\", \"ping\"]", port)
	if opts.Password != "" {
		cmdLines = append(cmdLines,
			"      - --requirepass",
			fmt.Sprintf("      - \"%s\"", escapeYAMLQuoted(opts.Password)),
			"      - --masterauth",
			fmt.Sprintf("      - \"%s\"", escapeYAMLQuoted(opts.Password)),
		)
		healthCmd = fmt.Sprintf("[\"CMD\", \"redis-cli\", \"-p\", \"%d\", \"-a\", \"%s\", \"ping\"]", port, escapeYAMLQuoted(opts.Password))
	}

	lines := []string{
		"services:",
		fmt.Sprintf("  %s:", svcName),
		"    image: redis:8-alpine",
		fmt.Sprintf("    container_name: fndeck-%s", svcName),
		"    restart: unless-stopped",
		"    ports:",
		fmt.Sprintf("      - \"%d:%d\"", port, port),
		fmt.Sprintf("      - \"%d:%d\"", busPort, busPort),
		"    command:",
	}
	lines = append(lines, cmdLines...)
	lines = append(lines,
		"    volumes:",
		fmt.Sprintf("      - %s:/data", volName),
		"    healthcheck:",
		fmt.Sprintf("      test: %s", healthCmd),
		"      interval: 5s",
		"      timeout: 3s",
		"      retries: 15",
		"",
		"volumes:",
		fmt.Sprintf("  %s:", volName),
	)

	return &v1.MemberComposeRes{
		ComposeYaml:   strings.Join(lines, "\n"),
		Label:         fmt.Sprintf("Redis Cluster 新%s编排（端口 %d / 总线 %d）", roleLabel, port, busPort),
		Summary:       fmt.Sprintf("已自动复用原集群密码并配置集群总线端口 %d。启动后点击「测试并并入集群」，系统将自动执行 CLUSTER MEET 握手，达到 2 个及以上主节点时自动均分全部 16384 槽生效（高可用故障转移建议 3 主）。", busPort),
		PreviewAddr:   fmt.Sprintf("%s:%d（%s）", newHost, port, roleLabel),
		EffectivePort: port,
	}, nil
}

type clusterNodeSummary struct {
	ID       string
	Addr     string
	IsMaster bool
	IsSelf   bool
	MasterID string
	Slots    int
	Failed   bool
}

func joinRedisClusterMember(ctx context.Context, target *entity.DataNodes, rawDSN, newHost string, port int, role string) (string, error) {
	opts, err := redisclient.ParseUniversalOptions(rawDSN, "")
	if err != nil {
		return "", err
	}
	newAddr := net.JoinHostPort(newHost, strconv.Itoa(port))

	pCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	// 1. 验证新节点已开启 Cluster 模式
	newClient := redis.NewClient(&redis.Options{
		Addr:     newAddr,
		Username: opts.Username,
		Password: opts.Password,
	})
	defer newClient.Close()
	if err = newClient.Ping(pCtx).Err(); err != nil {
		return "", gerror.Wrapf(err, "新节点 %s 连通性探测失败", newAddr)
	}
	if _, err = newClient.ClusterInfo(pCtx).Result(); err != nil {
		return "", gerror.NewCode(gcode.CodeBusinessValidationFailed, "目标 Redis 未开启 Cluster 模式，请确认使用本页生成的 Cluster 编排启动")
	}

	// 2. 选择一个在线的已有种子节点执行 CLUSTER MEET
	var seedClient *redis.Client
	var seedAddr string
	for _, addr := range opts.Addrs {
		if strings.EqualFold(addr, newAddr) {
			continue
		}
		sc := redis.NewClient(&redis.Options{
			Addr:     addr,
			Username: opts.Username,
			Password: opts.Password,
		})
		if sc.Ping(pCtx).Err() == nil {
			if _, cErr := sc.ClusterInfo(pCtx).Result(); cErr == nil {
				seedClient = sc
				seedAddr = addr
				break
			}
		}
		_ = sc.Close()
	}
	if seedClient == nil {
		return "", gerror.NewCode(gcode.CodeBusinessValidationFailed, "原集群种子节点未开启 Cluster 模式或不可达；若首个节点此前用单机编排启动，请先用 Cluster 编排重建首个节点")
	}
	defer seedClient.Close()

	if err = seedClient.ClusterMeet(pCtx, newHost, strconv.Itoa(port)).Err(); err != nil {
		return "", gerror.Wrapf(err, "通过种子节点 %s 执行 CLUSTER MEET 失败", seedAddr)
	}

	// 轮询等待最多 2.5 秒让集群拓扑收敛出新节点
	var nodes []clusterNodeSummary
	for i := 0; i < 10; i++ {
		rawNodes, nErr := seedClient.ClusterNodes(pCtx).Result()
		if nErr == nil {
			nodes = parseRedisClusterNodes(rawNodes)
			if containsClusterAddr(nodes, newAddr) {
				break
			}
		}
		time.Sleep(250 * time.Millisecond)
	}

	// 3. 根据当前集群槽位状态与目标角色自动收敛
	masters := make([]clusterNodeSummary, 0)
	replicaCounts := make(map[string]int)
	totalSlots := 0
	for _, n := range nodes {
		if n.Failed {
			continue
		}
		if n.IsMaster {
			masters = append(masters, n)
			totalSlots += n.Slots
		} else if n.MasterID != "" {
			replicaCounts[n.MasterID]++
		}
	}

	actionMsg := ""
	if role == "replica" {
		targetMaster := pickLeastReplicatedMaster(masters, replicaCounts, newAddr)
		if targetMaster == nil {
			return "", gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前集群暂无可跟随的主节点，请先加入至少 1 个主节点")
		}
		// 等待新节点也看到目标主节点再执行 CLUSTER REPLICATE
		for i := 0; i < 8; i++ {
			if raw, rErr := newClient.ClusterNodes(pCtx).Result(); rErr == nil && strings.Contains(raw, targetMaster.ID) {
				break
			}
			time.Sleep(250 * time.Millisecond)
		}
		if err = newClient.ClusterReplicate(pCtx, targetMaster.ID).Err(); err != nil {
			return "", gerror.Wrapf(err, "将 %s 挂载为主节点 %s 的从副本失败", newAddr, targetMaster.Addr)
		}
		actionMsg = fmt.Sprintf("已挂载为主分片 %s 的从副本", targetMaster.Addr)
	} else if totalSlots == 0 && len(masters) >= 2 {
		if err = assignInitialClusterSlots(pCtx, masters, opts.Username, opts.Password); err != nil {
			return "", gerror.Wrap(err, "集群节点已握手成功，但自动分配 16384 槽位失败")
		}
		actionMsg = fmt.Sprintf("已满 %d 个主节点并自动完成全部 16384 槽分配，集群已可读写", len(masters))
	} else if totalSlots == 0 {
		actionMsg = fmt.Sprintf("已完成 CLUSTER MEET 握手（当前 %d/2 个主节点，至少 2 主后将自动分槽生效）", len(masters))
	} else {
		actionMsg = fmt.Sprintf("新主分片已完成 CLUSTER MEET 入群（集群当前共 %d 个主节点，如需将旧槽迁移至新分片可执行 rebalance）", len(masters))
	}

	// 4. 自动去重追加至原集群连接串（Cluster 模式统一不带 /0）
	newItem := formatRedisMemberURI(opts.Username, opts.Password, newHost, port, opts.TLSConfig != nil)
	mergedDSN, total := appendUniqueRedisDSN(rawDSN, newItem, true)
	if err = saveExpandedRedisDSN(ctx, target.Id, mergedDSN); err != nil {
		return "", err
	}
	return fmt.Sprintf("成员 %s 已并入 Redis Cluster（共 %d 个入口节点，%s）", newAddr, total, actionMsg), nil
}

// parseRedisClusterNodes 解析 `CLUSTER NODES` 输出为结构化列表（剥离 @busport 后缀并统计槽数）。
func parseRedisClusterNodes(raw string) []clusterNodeSummary {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	res := make([]clusterNodeSummary, 0, len(lines))
	for _, line := range lines {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 8 {
			continue
		}
		addr := fields[1]
		if at := strings.Index(addr, "@"); at >= 0 {
			addr = addr[:at]
		}
		flags := fields[2]
		isMaster := strings.Contains(flags, "master")
		isSelf := strings.Contains(flags, "myself")
		failed := strings.Contains(flags, "fail") || strings.Contains(flags, "noaddr")
		masterID := fields[3]
		if masterID == "-" {
			masterID = ""
		}
		slots := 0
		for _, tok := range fields[8:] {
			if strings.HasPrefix(tok, "[") {
				continue
			}
			if dash := strings.Index(tok, "-"); dash > 0 {
				a, err1 := strconv.Atoi(tok[:dash])
				b, err2 := strconv.Atoi(tok[dash+1:])
				if err1 == nil && err2 == nil && b >= a {
					slots += b - a + 1
				}
			} else if _, err1 := strconv.Atoi(tok); err1 == nil {
				slots++
			}
		}
		res = append(res, clusterNodeSummary{
			ID:       fields[0],
			Addr:     addr,
			IsMaster: isMaster,
			IsSelf:   isSelf,
			MasterID: masterID,
			Slots:    slots,
			Failed:   failed,
		})
	}
	return res
}

func containsClusterAddr(nodes []clusterNodeSummary, targetAddr string) bool {
	for _, n := range nodes {
		if strings.EqualFold(n.Addr, targetAddr) {
			return true
		}
	}
	return false
}

func pickLeastReplicatedMaster(masters []clusterNodeSummary, replicaCounts map[string]int, excludeAddr string) *clusterNodeSummary {
	candidates := make([]clusterNodeSummary, 0, len(masters))
	for _, m := range masters {
		if strings.EqualFold(m.Addr, excludeAddr) {
			continue
		}
		candidates = append(candidates, m)
	}
	if len(candidates) == 0 {
		return nil
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		// 优先给已有槽位的主节点配从副本，其次选从副本数最少的
		iHasSlots := candidates[i].Slots > 0
		jHasSlots := candidates[j].Slots > 0
		if iHasSlots != jHasSlots {
			return iHasSlots
		}
		return replicaCounts[candidates[i].ID] < replicaCounts[candidates[j].ID]
	})
	return &candidates[0]
}

// assignInitialClusterSlots 将 0..16383 共 16384 个哈希槽均匀分配给当前所有主节点，完成冷启动初始化。
func assignInitialClusterSlots(ctx context.Context, masters []clusterNodeSummary, username, password string) error {
	const totalSlots = 16384
	count := len(masters)
	if count == 0 {
		return gerror.New("无可用主节点")
	}
	perNode := totalSlots / count
	start := 0
	for i, m := range masters {
		end := start + perNode - 1
		if i == count-1 {
			end = totalSlots - 1
		}
		mc := redis.NewClient(&redis.Options{
			Addr:     m.Addr,
			Username: username,
			Password: password,
		})
		err := mc.ClusterAddSlotsRange(ctx, start, end).Err()
		_ = mc.Close()
		if err != nil {
			return gerror.Wrapf(err, "为主节点 %s 分配槽位 %d-%d 失败", m.Addr, start, end)
		}
		start = end + 1
	}
	return nil
}

// ---------- 通用辅助函数 ----------

func saveExpandedRedisDSN(ctx context.Context, nodeID int64, mergedDSN string) error {
	cipher, err := crypto.EncryptSecret(mergedDSN)
	if err != nil {
		return gerror.Wrap(err, "加密合并后的集群连接串失败")
	}
	preview := MaskEndpointPreview(consts.DataEngineRedis, mergedDSN)
	_, err = dao.DataNodes.Ctx(ctx).Where(do.DataNodes{Id: nodeID}).Data(do.DataNodes{
		DsnCipher:       cipher,
		EndpointPreview: preview,
		Status:          consts.NodeStatusOnline,
		LastCheckAt:     gtime.Now(),
		LastError:       "",
	}).Update()
	if err != nil {
		return gerror.Wrap(err, "保存扩容后的集群连接串失败")
	}
	return nil
}

func formatRedisMemberURI(username, password, host string, port int, useTLS bool) string {
	scheme := "redis"
	if useTLS {
		scheme = "rediss"
	}
	u := &url.URL{
		Scheme: scheme,
		Host:   net.JoinHostPort(host, strconv.Itoa(port)),
	}
	if username != "" || password != "" {
		u.User = url.UserPassword(username, password)
	}
	return u.String()
}

// appendUniqueRedisDSN 将新成员 URI 追加到逗号分隔的连接串中，按 host:port 去重，stripDB=true 时清理旧单地址上的 /0 路径。
func appendUniqueRedisDSN(existingRaw, newItem string, stripDB bool) (string, int) {
	parts := strings.Split(existingRaw, ",")
	seen := make(map[string]struct{})
	out := make([]string, 0, len(parts)+1)

	normalize := func(item string) (cleaned, hostKey string) {
		item = strings.TrimSpace(item)
		if item == "" {
			return "", ""
		}
		if strings.Contains(item, "://") {
			if u, err := url.Parse(item); err == nil && u.Host != "" {
				if stripDB {
					u.Path = ""
				}
				host := u.Host
				if !strings.Contains(host, ":") {
					host += ":6379"
				}
				return u.String(), strings.ToLower(host)
			}
		}
		h := item
		if !strings.Contains(h, ":") {
			h += ":6379"
		}
		return item, strings.ToLower(h)
	}

	for _, p := range parts {
		c, k := normalize(p)
		if k == "" {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, c)
	}
	c, k := normalize(newItem)
	if k != "" {
		if _, dup := seen[k]; !dup {
			seen[k] = struct{}{}
			out = append(out, c)
		}
	}
	return strings.Join(out, ","), len(out)
}

func sanitizeMemberHost(raw string) (string, error) {
	h := strings.TrimSpace(raw)
	if h == "" {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "目标服务器 IP 或主机名不能为空")
	}
	if !memberHostRe.MatchString(h) {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "目标服务器 IP / 主机名包含非法字符")
	}
	if strings.EqualFold(h, "localhost") || h == "127.0.0.1" || h == "::1" {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "请填写 Hub 与集群节点间互通的局域网/公网 IP，不要填 127.0.0.1 或 localhost")
	}
	return h, nil
}

func safeMemberServiceName(preferred, fallback string) string {
	s := strings.ToLower(strings.TrimSpace(preferred))
	if s == "" {
		s = strings.ToLower(strings.TrimSpace(fallback))
	}
	s = memberSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-_")
	if s == "" {
		return "data-member"
	}
	return s
}

func safePGDBSlug(dbName string) string {
	s := strings.ToLower(strings.TrimSpace(dbName))
	s = pgDBSlugClean.ReplaceAllString(s, "_")
	s = strings.Trim(s, "_-")
	if s == "" {
		return "fndeck_apps"
	}
	return s
}

func escapeYAMLQuoted(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

func escapeShellDoubleQuote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, `$`, `\$`)
	s = strings.ReplaceAll(s, "`", "\\`")
	return s
}
