package hubjoin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/service/autoupdate"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

type storedJoinRecord struct {
	PGHostOverride    string `json:"pg_host_override,omitempty"`
	RedisHostOverride string `json:"redis_host_override,omitempty"`
	IssuedBy          int64  `json:"issued_by,omitempty"`
	ExpiresAt         string `json:"expires_at"`
}

func hashJoinToken(raw string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(raw)))
	return hex.EncodeToString(sum[:])
}

func generateJoinToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return joinTokenPrefix + hex.EncodeToString(buf), nil
}

// IssueJoinToken 签发一枚 10 分钟有效、用完即焚的新 Hub 副本集群加入令牌。
// 仅在已启用共享 Redis 时允许签发；Redis 中仅保存令牌的 SHA-256 哈希，不保存明文。
func IssueJoinToken(ctx context.Context, operatorUserID int64, in IssueJoinTokenInput) (*IssueJoinTokenResult, error) {
	rc := redisclient.Default()
	if rc == nil {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "多 Hub 集群模式必须先配置共享 Redis（FNDECK_REDIS_URL）")
	}
	if strings.TrimSpace(os.Getenv("FNDECK_DB_DSN")) == "" {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前 Hub 未配置 FNDECK_DB_DSN，无法生成集群引导信息")
	}
	if strings.TrimSpace(os.Getenv("FNDECK_MASTER_KEY")) == "" || strings.TrimSpace(os.Getenv("FNDECK_JWT_SECRET")) == "" {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "当前 Hub 缺少 FNDECK_MASTER_KEY 或 FNDECK_JWT_SECRET，无法签发集群加入令牌")
	}

	ttlSec := in.TTLSec
	if ttlSec <= 0 {
		ttlSec = defaultJoinTTLSec
	}
	if ttlSec < 60 {
		ttlSec = 60
	}
	if ttlSec > 3600 {
		ttlSec = 3600
	}

	token, err := generateJoinToken()
	if err != nil {
		return nil, gerror.Wrap(err, "生成 Hub 集群加入令牌失败")
	}
	expiresAt := time.Now().Add(time.Duration(ttlSec) * time.Second)
	rec := storedJoinRecord{
		PGHostOverride:    strings.TrimSpace(in.PGHostOverride),
		RedisHostOverride: strings.TrimSpace(in.RedisHostOverride),
		IssuedBy:          operatorUserID,
		ExpiresAt:         expiresAt.Format(time.RFC3339),
	}
	rawRec, err := json.Marshal(rec)
	if err != nil {
		return nil, gerror.Wrap(err, "序列化 Hub 加入令牌记录失败")
	}

	rCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err = rc.Set(rCtx, joinRedisKeyPrefix+hashJoinToken(token), rawRec, time.Duration(ttlSec)*time.Second).Err(); err != nil {
		return nil, gerror.Wrap(err, "写入 Hub 集群加入令牌到 Redis 失败")
	}

	hub := tunnel.DefaultHub()
	peers := hub.ListLiveHubPeerURLs(ctx)
	if len(peers) == 0 {
		peers = hub.PeerURLs()
	}
	consensus := autoupdate.SnapshotHubCluster(ctx)
	expected := consensus.Expected
	if len(consensus.Instances) > expected {
		expected = len(consensus.Instances)
	}
	if expected < 1 {
		expected = 1
	}

	return &IssueJoinTokenResult{
		JoinToken:        token,
		ExpiresAt:        expiresAt.Format(time.RFC3339),
		TTLSec:           ttlSec,
		BootstrapHubs:    peers,
		ExpectedReplicas: expected + 1,
	}, nil
}

// ExchangeJoinToken 原子消费一次性加入令牌（Redis GETDEL 用完即焚）并组装集群引导包。
func ExchangeJoinToken(ctx context.Context, rawToken string) (*ClusterBootstrapBundle, error) {
	token := strings.TrimSpace(rawToken)
	if !strings.HasPrefix(token, joinTokenPrefix) || len(token) < 24 {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "无效的 Hub 集群加入令牌")
	}
	rc := redisclient.Default()
	if rc == nil {
		return nil, gerror.NewCode(gcode.CodeInternalError, "当前 Hub 未启用共享 Redis，无法完成集群引导")
	}

	rCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	key := joinRedisKeyPrefix + hashJoinToken(token)
	rawRec, err := rc.GetDel(rCtx, key).Bytes()
	if err != nil || len(rawRec) == 0 {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "Hub 集群加入令牌无效、已过期或已被使用")
	}

	var rec storedJoinRecord
	if err = json.Unmarshal(rawRec, &rec); err != nil {
		return nil, gerror.Wrap(err, "解析 Hub 加入令牌记录失败")
	}

	pgInfo, err := parsePGDSN(os.Getenv("FNDECK_DB_DSN"))
	if err != nil {
		return nil, gerror.Wrap(err, "主 Hub PostgreSQL 连接串解析失败")
	}
	redisInfo, err := parseRedisDSN(os.Getenv("FNDECK_REDIS_URL"))
	if err != nil {
		return nil, gerror.Wrap(err, "主 Hub Redis 连接串解析失败")
	}

	hub := tunnel.DefaultHub()
	selfPeerURLs := hub.PeerURLs()
	selfHostIPs := extractHostsFromURLs(selfPeerURLs)
	pgCandidates := buildServiceCandidates(pgInfo.HostPort, rec.PGHostOverride, selfHostIPs, "FNDECK_PG_PORT")
	redisCandidates := buildServiceCandidates(redisInfo.HostPort, rec.RedisHostOverride, selfHostIPs, "FNDECK_REDIS_PORT")

	if len(pgCandidates) == 0 || len(redisCandidates) == 0 {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "无法推导跨机可达的 PG 或 Redis 地址，请在签发令牌时显式填写覆盖地址或配置主 Hub 的 FNDECK_HUB_PEER_URL")
	}

	peers := hub.ListLiveHubPeerURLs(ctx)
	if len(peers) == 0 {
		peers = selfPeerURLs
	}
	consensus := autoupdate.SnapshotHubCluster(ctx)
	expected := consensus.Expected
	if len(consensus.Instances) > expected {
		expected = len(consensus.Instances)
	}
	if expected < 1 {
		expected = 1
	}

	return &ClusterBootstrapBundle{
		PGUser:           pgInfo.User,
		PGPassword:       pgInfo.Password,
		PGDatabase:       pgInfo.Database,
		PGSSLMode:        pgInfo.SSLMode,
		PGCandidates:     pgCandidates,
		RedisPassword:    redisInfo.Password,
		RedisDB:          redisInfo.DB,
		RedisTLS:         redisInfo.TLS,
		RedisCandidates:  redisCandidates,
		MasterKey:        strings.TrimSpace(os.Getenv("FNDECK_MASTER_KEY")),
		JWTSecret:        strings.TrimSpace(os.Getenv("FNDECK_JWT_SECRET")),
		BaseDomain:       strings.TrimSpace(os.Getenv("FNDECK_BASE_DOMAIN")),
		PublicScheme:     strings.TrimSpace(os.Getenv("FNDECK_PUBLIC_SCHEME")),
		HubInternalURL:   strings.TrimSpace(os.Getenv("FNDECK_HUB_INTERNAL_URL")),
		HubPublicURL:     strings.TrimSpace(os.Getenv("FNDECK_HUB_PUBLIC_URL")),
		ExpectedReplicas: expected + 1,
		HubPeers:         peers,
	}, nil
}

func extractHostsFromURLs(urls []string) []string {
	seen := make(map[string]struct{}, len(urls))
	out := make([]string, 0, len(urls))
	for _, raw := range urls {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil {
			continue
		}
		h := strings.TrimSpace(u.Hostname())
		if h == "" || isContainerLocalAlias(h) {
			continue
		}
		if _, ok := seen[h]; ok {
			continue
		}
		seen[h] = struct{}{}
		out = append(out, h)
	}
	return out
}
