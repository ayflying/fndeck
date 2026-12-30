// Package hubjoin 实现新 Hub 副本凭「任意在线 Hub 地址 + 10 分钟一次性加入令牌」
// 自动拉取集群共享 PG/Redis 多 IP 候选池与核心密钥、经 netpool 并发竞速择优直连并持久化落盘的能力。
package hubjoin

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	joinTokenPrefix    = "fnh_"
	joinRedisKeyPrefix = "fnd:hub:join:"
	defaultJoinTTLSec  = 600 // 默认 10 分钟过期，用完即焚
	clusterEnvFilename = "hub-cluster.env"
)

// IssueJoinTokenInput 为管理员签发新 Hub 加入令牌时的可选提示参数。
type IssueJoinTokenInput struct {
	TTLSec           int    // 可选：令牌有效期（秒），默认 600，范围 60~3600
	PGHostOverride   string // 可选：覆盖共享 PostgreSQL 对外可达主机:端口（逗号分隔）
	RedisHostOverride string // 可选：覆盖共享 Redis 对外可达主机:端口（逗号分隔）
}

// IssueJoinTokenResult 返回给控制台用于生成极简部署清单的令牌与引导信息。
type IssueJoinTokenResult struct {
	JoinToken        string   `json:"join_token"`
	ExpiresAt        string   `json:"expires_at"`
	TTLSec           int      `json:"ttl_sec"`
	BootstrapHubs    []string `json:"bootstrap_hubs"`
	ExpectedReplicas int      `json:"expected_replicas"`
}

// ClusterBootstrapBundle 为主 Hub 原子消费一次性令牌后返回给新 Hub 的集群引导包。
// 仅在受一次性强令牌保护的 /internal/cluster/join 响应中返回一次，新 Hub 落地后自动用完即焚。
type ClusterBootstrapBundle struct {
	PGUser           string   `json:"pg_user"`
	PGPassword       string   `json:"pg_password"`
	PGDatabase       string   `json:"pg_database"`
	PGSSLMode        string   `json:"pg_sslmode"`
	PGCandidates     []string `json:"pg_candidates"`
	RedisPassword    string   `json:"redis_password"`
	RedisDB          int      `json:"redis_db"`
	RedisTLS         bool     `json:"redis_tls"`
	RedisCandidates  []string `json:"redis_candidates"`
	MasterKey        string   `json:"master_key"`
	JWTSecret        string   `json:"jwt_secret"`
	BaseDomain       string   `json:"base_domain"`
	PublicScheme     string   `json:"public_scheme"`
	HubInternalURL   string   `json:"hub_internal_url"`
	HubPublicURL     string   `json:"hub_public_url"`
	ExpectedReplicas int      `json:"expected_replicas"`
	HubPeers         []string `json:"hub_peers,omitempty"`
}

type parsedPGDSN struct {
	User     string
	Password string
	Database string
	SSLMode  string
	HostPort string
}

type parsedRedisDSN struct {
	Password string
	DB       int
	TLS      bool
	HostPort string
}

func parsePGDSN(raw string) (parsedPGDSN, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return parsedPGDSN{}, fmt.Errorf("无效的 PostgreSQL 连接串")
	}
	pass, _ := u.User.Password()
	sslMode := strings.TrimSpace(u.Query().Get("sslmode"))
	if sslMode == "" {
		sslMode = "disable"
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		port = "5432"
	}
	return parsedPGDSN{
		User:     u.User.Username(),
		Password: pass,
		Database: strings.TrimPrefix(u.Path, "/"),
		SSLMode:  sslMode,
		HostPort: net.JoinHostPort(host, port),
	}, nil
}

func parseRedisDSN(raw string) (parsedRedisDSN, error) {
	first := strings.TrimSpace(strings.Split(raw, ",")[0])
	u, err := url.Parse(first)
	if err != nil || u.Host == "" {
		return parsedRedisDSN{}, fmt.Errorf("无效的 Redis 连接串")
	}
	pass, _ := u.User.Password()
	dbNum := 0
	if p := strings.TrimPrefix(strings.TrimSpace(u.Path), "/"); p != "" {
		if n, convErr := strconv.Atoi(p); convErr == nil && n >= 0 {
			dbNum = n
		}
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		port = "6379"
	}
	return parsedRedisDSN{
		Password: pass,
		DB:       dbNum,
		TLS:      strings.EqualFold(u.Scheme, "rediss"),
		HostPort: net.JoinHostPort(host, port),
	}, nil
}

// buildServiceCandidates 将服务原地址（可能是容器内部别名 postgres:5432 / redis:6379）
// 与本 Hub 对外可达宿主机 IP 池及外部映射端口合并，生成跨机新 Hub 可直接竞速择优的 host:port 候选池。
func buildServiceCandidates(origHostPort, overrideRaw string, hubHostIPs []string, mappedPortEnv string) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0, 6)
	add := func(hp string) {
		hp = strings.TrimSpace(hp)
		if hp == "" {
			return
		}
		h, p, err := net.SplitHostPort(hp)
		if err != nil || h == "" || p == "" {
			return
		}
		norm := net.JoinHostPort(h, p)
		if _, ok := seen[norm]; ok {
			return
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}

	// 1. 管理员显式覆盖优先
	for _, part := range strings.Split(overrideRaw, ",") {
		add(part)
	}

	// 2. 若原连接串本身已经是跨机可达主机/IP，直接纳入候选
	origHost, origPort, _ := net.SplitHostPort(origHostPort)
	if !isContainerLocalAlias(origHost) {
		add(origHostPort)
	}

	// 3. 当原连接串是同机容器别名（postgres/redis/localhost）时，结合本 Hub 可达宿主机 IP + 外部映射端口生成候选池
	extPort := strings.TrimSpace(os.Getenv(mappedPortEnv))
	if extPort == "" {
		extPort = origPort
	}
	if extPort != "" {
		for _, ip := range hubHostIPs {
			add(net.JoinHostPort(ip, extPort))
		}
	}
	return out
}

func isContainerLocalAlias(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "" || h == "postgres" || h == "redis" || h == "hub" || h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// formatPGDSNs 按选中的最优 host:port 组装 golang-migrate 与 GoFrame 双格式连接串。
func formatPGDSNs(b ClusterBootstrapBundle, hostPort string) (migrateDSN, gfLink string) {
	user := url.UserPassword(b.PGUser, b.PGPassword).String()
	sslMode := b.PGSSLMode
	if sslMode == "" {
		sslMode = "disable"
	}
	migrateDSN = fmt.Sprintf("postgres://%s@%s/%s?sslmode=%s", user, hostPort, b.PGDatabase, sslMode)
	gfLink = fmt.Sprintf("pgsql:%s:%s@tcp(%s)/%s?sslmode=%s", b.PGUser, b.PGPassword, hostPort, b.PGDatabase, sslMode)
	return migrateDSN, gfLink
}

// formatRedisDSN 按选中的最优 host:port 组装标准 Redis URL。
func formatRedisDSN(b ClusterBootstrapBundle, hostPort string) string {
	scheme := "redis"
	if b.RedisTLS {
		scheme = "rediss"
	}
	auth := ""
	if b.RedisPassword != "" {
		auth = ":" + url.QueryEscape(b.RedisPassword) + "@"
	}
	return fmt.Sprintf("%s://%s%s/%d", scheme, auth, hostPort, b.RedisDB)
}

// resolveClusterEnvPath 返回持久化引导文件的绝对/相对路径，复用已有数据卷保证容器重建不丢集群凭据。
func resolveClusterEnvPath() string {
	if p := strings.TrimSpace(os.Getenv("FNDECK_CLUSTER_ENV_FILE")); p != "" {
		return p
	}
	dir := strings.TrimSpace(os.Getenv("FNDECK_ARTIFACT_DIR"))
	if dir == "" {
		dir = "/data/artifacts"
	}
	return filepath.Join(dir, clusterEnvFilename)
}

// writeEnvFileAtomic 以 0600 权限原子落盘 key=value 环境变量文件（避免异常断电写出半截文件）。
func writeEnvFileAtomic(path string, kvs map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	keys := make([]string, 0, len(kvs))
	for k := range kvs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var sb strings.Builder
	sb.WriteString("# fndeck Hub 集群自动引导持久化配置（自动生成，权限 0600，请勿提交到代码仓库）\n")
	for _, k := range keys {
		v := strings.TrimSpace(kvs[k])
		if v == "" {
			continue
		}
		sb.WriteString(k)
		sb.WriteByte('=')
		sb.WriteString(strconv.Quote(v))
		sb.WriteByte('\n')
	}

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(sb.String()), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
