package hubjoin

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestBuildServiceCandidatesReplacesContainerAlias(t *testing.T) {
	cands := buildServiceCandidates("postgres:5432", "", []string{"10.7.122.184", "192.168.50.140"}, "FNDECK_PG_PORT_TEST_UNSET")
	if len(cands) != 2 || cands[0] != "10.7.122.184:5432" || cands[1] != "192.168.50.140:5432" {
		t.Fatalf("buildServiceCandidates 异常: %v", cands)
	}

	t.Setenv("FNDECK_PG_PORT_TEST", "5434")
	candsWithPort := buildServiceCandidates("postgres:5432", "", []string{"10.7.122.184"}, "FNDECK_PG_PORT_TEST")
	if len(candsWithPort) != 1 || candsWithPort[0] != "10.7.122.184:5434" {
		t.Fatalf("buildServiceCandidates 外部映射端口异常: %v", candsWithPort)
	}
}

func TestEnsureBootstrappedFromEnvAndPersistence(t *testing.T) {
	// 起两个本地 TCP 监听器分别模拟可达 PG 与 Redis，并准备一个不可达端口放前面检验自动择优
	pgLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pgLn.Close()
	go func() {
		for {
			c, aErr := pgLn.Accept()
			if aErr != nil {
				return
			}
			_ = c.Close()
		}
	}()

	redisLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer redisLn.Close()
	go func() {
		for {
			c, aErr := redisLn.Accept()
			if aErr != nil {
				return
			}
			_ = c.Close()
		}
	}()

	badLn, _ := net.Listen("tcp", "127.0.0.1:0")
	badAddr := badLn.Addr().String()
	_ = badLn.Close()

	var consumed atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/cluster/join" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var req joinRequestBody
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.JoinToken != "fnh_valid_test_token_1234567890" || !consumed.CompareAndSwap(false, true) {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(joinResponseBody{Error: "令牌已失效或已使用"})
			return
		}
		_ = json.NewEncoder(w).Encode(joinResponseBody{
			Bundle: &ClusterBootstrapBundle{
				PGUser:           "fndeck",
				PGPassword:       "pgpass123",
				PGDatabase:       "fndeck",
				PGSSLMode:        "disable",
				PGCandidates:     []string{badAddr, pgLn.Addr().String()},
				RedisPassword:    "rdpass456",
				RedisDB:          0,
				RedisCandidates:  []string{badAddr, redisLn.Addr().String()},
				MasterKey:        "0123456789abcdef0123456789abcdef",
				JWTSecret:        "jwt_secret_test",
				BaseDomain:       "fn.example.com",
				PublicScheme:     "https",
				HubInternalURL:   "https://fn.example.com",
				HubPublicURL:     "https://fn.example.com",
				ExpectedReplicas: 2,
			},
		})
	}))
	defer srv.Close()

	tmpDir := t.TempDir()
	envFile := filepath.Join(tmpDir, "hub-cluster.env")
	t.Setenv("FNDECK_CLUSTER_ENV_FILE", envFile)
	t.Setenv("FNDECK_DB_DSN", "")
	t.Setenv("GF_DATABASE_DEFAULT_LINK", "")
	t.Setenv("FNDECK_REDIS_URL", "")
	t.Setenv("FNDECK_MASTER_KEY", "")
	t.Setenv("FNDECK_JWT_SECRET", "")
	t.Setenv("FNDECK_BOOTSTRAP_HUB", srv.URL)
	t.Setenv("FNDECK_HUB_JOIN_TOKEN", "fnh_valid_test_token_1234567890")

	if err := EnsureBootstrappedFromEnv(context.Background()); err != nil {
		t.Fatalf("首次引导失败: %v", err)
	}
	if !strings.Contains(os.Getenv("FNDECK_DB_DSN"), pgLn.Addr().String()) {
		t.Fatalf("未择优选中可达 PG 地址: %q", os.Getenv("FNDECK_DB_DSN"))
	}
	if !strings.Contains(os.Getenv("FNDECK_REDIS_URL"), redisLn.Addr().String()) {
		t.Fatalf("未择优选中可达 Redis 地址: %q", os.Getenv("FNDECK_REDIS_URL"))
	}
	if os.Getenv("FNDECK_MASTER_KEY") != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("未注入 MASTER_KEY")
	}

	// 模拟容器重启：清空进程环境变量与令牌，验证直接从 hub-cluster.env 恢复而不再调用主 Hub
	t.Setenv("FNDECK_DB_DSN", "")
	t.Setenv("FNDECK_REDIS_URL", "")
	t.Setenv("FNDECK_HUB_JOIN_TOKEN", "")
	if err := EnsureBootstrappedFromEnv(context.Background()); err != nil {
		t.Fatalf("从本地持久化文件恢复失败: %v", err)
	}
	if !strings.Contains(os.Getenv("FNDECK_DB_DSN"), pgLn.Addr().String()) {
		t.Fatalf("重启恢复的 PG DSN 异常: %q", os.Getenv("FNDECK_DB_DSN"))
	}
}
