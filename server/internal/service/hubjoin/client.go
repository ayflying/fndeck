package hubjoin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"

	"github.com/ayflying/fndeck/server/internal/netpool"
)

type joinRequestBody struct {
	JoinToken string `json:"join_token"`
}

type joinResponseBody struct {
	Bundle *ClusterBootstrapBundle `json:"bundle,omitempty"`
	Error  string                  `json:"error,omitempty"`
}

// EnsureBootstrappedFromEnv 在 fndeck-migrate 与 fndeck-hub 启动最早期执行自动引导：
// 1. 若外部环境已完整提供 FNDECK_DB_DSN，直接跳过（100% 兼容传统 .env 手动模式）；
// 2. 若本地持久化引导文件 hub-cluster.env 已存在，直接加载补齐环境变量（重启免重新签发令牌）；
// 3. 若配置了 FNDECK_BOOTSTRAP_HUB + FNDECK_HUB_JOIN_TOKEN，自动并发竞速连上最快引导 Hub，
//    一次性换取集群引导包、测速选出本机最快可达的 PG 与 Redis，原子落盘 hub-cluster.env 并注入当前进程环境。
func EnsureBootstrappedFromEnv(ctx context.Context) error {
	if strings.TrimSpace(os.Getenv("FNDECK_DB_DSN")) != "" {
		return nil
	}

	envPath := resolveClusterEnvPath()
	if _, err := os.Stat(envPath); err == nil {
		loaded, loadErr := godotenv.Read(envPath)
		if loadErr != nil {
			return fmt.Errorf("加载持久化集群引导文件 %s 失败: %w", envPath, loadErr)
		}
		// 仅填充缺失或为空字符串的环境变量，既兼容编排中显式留空项，又不覆盖非空手动覆盖值
		for k, v := range loaded {
			if strings.TrimSpace(v) == "" {
				continue
			}
			if strings.TrimSpace(os.Getenv(k)) == "" {
				_ = os.Setenv(k, v)
			}
		}
		if strings.TrimSpace(os.Getenv("FNDECK_DB_DSN")) != "" {
			fmt.Printf("[hub-bootstrap] 已从持久化文件 %s 恢复集群连接与凭据\n", envPath)
			return nil
		}
	}

	rawHubs := strings.TrimSpace(os.Getenv("FNDECK_BOOTSTRAP_HUB"))
	joinToken := strings.TrimSpace(os.Getenv("FNDECK_HUB_JOIN_TOKEN"))
	if rawHubs == "" || joinToken == "" {
		return nil
	}

	bundle, usedHub, err := fetchClusterBootstrapBundle(ctx, rawHubs, joinToken)
	if err != nil {
		return err
	}

	pgHostPort := pickFastestServiceAddr(ctx, bundle.PGCandidates)
	if pgHostPort == "" {
		return fmt.Errorf("集群引导成功，但所有 PostgreSQL 候选地址均不可达: %v", bundle.PGCandidates)
	}
	redisHostPort := pickFastestServiceAddr(ctx, bundle.RedisCandidates)
	if redisHostPort == "" {
		return fmt.Errorf("集群引导成功，但所有 Redis 候选地址均不可达: %v", bundle.RedisCandidates)
	}

	migrateDSN, gfLink := formatPGDSNs(*bundle, pgHostPort)
	redisURL := formatRedisDSN(*bundle, redisHostPort)

	kvs := map[string]string{
		"FNDECK_DB_DSN":            migrateDSN,
		"GF_DATABASE_DEFAULT_LINK": gfLink,
		"FNDECK_REDIS_URL":         redisURL,
		"FNDECK_MASTER_KEY":        bundle.MasterKey,
		"FNDECK_JWT_SECRET":        bundle.JWTSecret,
		"FNDECK_BASE_DOMAIN":       bundle.BaseDomain,
		"FNDECK_PUBLIC_SCHEME":     bundle.PublicScheme,
		"FNDECK_HUB_INTERNAL_URL":  bundle.HubInternalURL,
		"FNDECK_HUB_PUBLIC_URL":    bundle.HubPublicURL,
		"FNDECK_HUB_REPLICAS":      strconv.Itoa(bundle.ExpectedReplicas),
	}

	// 仅在外部未显式指定时才覆盖环境变量，允许宿主机编排按需覆盖局部字段（如 FNDECK_HUB_REPLICAS）
	for k, v := range kvs {
		if strings.TrimSpace(v) == "" {
			continue
		}
		if strings.TrimSpace(os.Getenv(k)) == "" {
			_ = os.Setenv(k, v)
		}
	}

	if writeErr := writeEnvFileAtomic(envPath, kvs); writeErr != nil {
		fmt.Fprintf(os.Stderr, "[hub-bootstrap] 警告：集群引导已生效，但写入持久化文件 %s 失败（重启后可能需重新签发令牌）：%v\n", envPath, writeErr)
	} else {
		fmt.Printf("[hub-bootstrap] 已通过 %s 自动入群并持久化配置至 %s（PG=%s, Redis=%s）\n", usedHub, envPath, pgHostPort, redisHostPort)
	}
	return nil
}

func fetchClusterBootstrapBundle(ctx context.Context, rawHubs, joinToken string) (*ClusterBootstrapBundle, string, error) {
	candidates := netpool.NormalizeURLs([]string{rawHubs}, netpool.SchemeHTTP, "", false)
	if len(candidates) == 0 {
		return nil, "", fmt.Errorf("FNDECK_BOOTSTRAP_HUB 未包含有效的 HTTP/HTTPS 地址")
	}
	if len(candidates) > 1 {
		if win, _, ok := netpool.RaceFastest(ctx, candidates, 2*time.Second); ok {
			candidates = netpool.MergeEndpoints([]string{win}, candidates)
		}
	}

	reqBody, _ := json.Marshal(joinRequestBody{JoinToken: joinToken})
	client := &http.Client{Timeout: 15 * time.Second}
	var lastErr error

	for _, hubBase := range candidates {
		endpoint := strings.TrimRight(hubBase, "/") + "/internal/cluster/join"
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("请求引导 Hub %s 失败: %w", hubBase, err)
			continue
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		var parsed joinResponseBody
		_ = json.Unmarshal(raw, &parsed)
		if resp.StatusCode != http.StatusOK || parsed.Bundle == nil {
			msg := strings.TrimSpace(parsed.Error)
			if msg == "" {
				msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
			}
			// 401/403 表示令牌本身无效或已被消费，立即返回不再盲目重试其他节点
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				return nil, "", fmt.Errorf("Hub 入群令牌校验失败（%s）：%s", hubBase, msg)
			}
			lastErr = fmt.Errorf("引导 Hub %s 返回错误：%s", hubBase, msg)
			continue
		}
		return parsed.Bundle, hubBase, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("所有引导 Hub 均不可达")
	}
	return nil, "", lastErr
}

func pickFastestServiceAddr(ctx context.Context, candidates []string) string {
	clean := netpool.MergeEndpoints(candidates)
	if len(clean) == 0 {
		return ""
	}
	if len(clean) == 1 {
		return clean[0]
	}
	if win, _, ok := netpool.RaceFastest(ctx, clean, 2*time.Second); ok {
		return win
	}
	return clean[0]
}
