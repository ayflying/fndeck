package appdata

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

func TestBuildRedisUniversalOptionsFromEnv(t *testing.T) {
	t.Setenv("FNDECK_REDIS_URL", "")
	t.Setenv("FNDECK_REDIS_ADDRS", "")
	if _, enabled, err := redisclient.BuildUniversalOptionsFromEnv(); err != nil || enabled {
		t.Fatalf("未配置 Redis 时应返回 disabled，got enabled=%v err=%v", enabled, err)
	}

	t.Setenv("FNDECK_REDIS_URL", "redis://:secret123@redis.local:6379/3")
	opts, enabled, err := redisclient.BuildUniversalOptionsFromEnv()
	if err != nil || !enabled {
		t.Fatalf("单机 URL 解析失败: enabled=%v err=%v", enabled, err)
	}
	if len(opts.Addrs) != 1 || opts.Addrs[0] != "redis.local:6379" || opts.Password != "secret123" || opts.DB != 3 {
		t.Fatalf("单机解析结果异常: %+v", opts)
	}

	t.Setenv("FNDECK_REDIS_URL", "redis://:clusterpw@n1:6379/2,n2:6379,n3:6380")
	opts, enabled, err = redisclient.BuildUniversalOptionsFromEnv()
	if err != nil || !enabled {
		t.Fatalf("Cluster URL 解析失败: enabled=%v err=%v", enabled, err)
	}
	if len(opts.Addrs) != 3 || opts.DB != 0 || opts.Password != "clusterpw" {
		t.Fatalf("Cluster 模式应自动归零 DB 且保留 3 节点，got %+v", opts)
	}
}

func TestRedisKVKeyHashTagAndGlobEscape(t *testing.T) {
	got := redisKVKey(42, "user:1")
	if got != "fnd:kv:{app:42}:user:1" {
		t.Fatalf("期望带 Hash Tag 键名 fnd:kv:{app:42}:user:1，实际为 %q", got)
	}
	if esc := escapeRedisGlob("a*b?c[1]"); esc != `a\*b\?c\[1\]` {
		t.Fatalf("glob 转义结果不符合预期: %q", esc)
	}
}

func TestValidateSingleSQLStatement(t *testing.T) {
	allowed := []string{
		`CREATE TABLE IF NOT EXISTS todos (id BIGSERIAL PRIMARY KEY, title TEXT NOT NULL);`,
		`SELECT 'a;b' AS s, $$c;d$$ AS d -- 注释;分号`,
		`INSERT INTO todos(title) VALUES ($1) RETURNING id, title`,
		`/* reset role 仅在注释里 */ SELECT 1`,
	}
	for _, q := range allowed {
		if _, err := validateSingleSQLStatement(q); err != nil {
			t.Fatalf("合法 SQL 被误拦: %q -> %v", q, err)
		}
	}

	blocked := []string{
		`SELECT 1; DROP TABLE todos`,
		`RESET ROLE`,
		`SET LOCAL ROLE postgres`,
		`SET SESSION AUTHORIZATION postgres`,
		`COPY todos FROM PROGRAM 'id'`,
		`ALTER SYSTEM SET max_connections = 999`,
	}
	for _, q := range blocked {
		if _, err := validateSingleSQLStatement(q); err == nil {
			t.Fatalf("危险或多语句 SQL 未被拦截: %q", q)
		}
	}
}

func TestExpectsResultRows(t *testing.T) {
	cases := map[string]bool{
		"SELECT id FROM todos":                       true,
		"WITH c AS (SELECT 1) SELECT * FROM c":       true,
		"INSERT INTO todos(t) VALUES ($1) RETURNING": true,
		"CREATE TABLE todos (id INT)":                false,
		"UPDATE todos SET done = true WHERE id = $1": false,
		"DELETE FROM todos WHERE id = $1":            false,
	}
	for sqlText, want := range cases {
		if got := expectsResultRows(sqlText); got != want {
			t.Fatalf("expectsResultRows(%q) = %v, want %v", sqlText, got, want)
		}
	}
}

func TestNormalizePGValue(t *testing.T) {
	if got := normalizePGValue([]byte(`{"ok":true}`), "JSONB"); got == nil {
		t.Fatalf("JSONB 解析失败")
	}
	num := normalizePGValue([]byte("12.34"), "NUMERIC")
	if n, ok := num.(json.Number); !ok || n.String() != "12.34" {
		t.Fatalf("NUMERIC 应转为 json.Number，实际为 %#v", num)
	}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	if s, ok := normalizePGValue(now, "TIMESTAMPTZ").(string); !ok || s == "" {
		t.Fatalf("时间字段应格式化为字符串，实际为 %#v", s)
	}
}
