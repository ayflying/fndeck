package bootstrap

import (
	"testing"
	"time"
)

func TestBuildConfigNodeFromEnvDefaults(t *testing.T) {
	t.Setenv("GF_DATABASE_DEFAULT_LINK", "pgsql:fndeck:secret@tcp(127.0.0.1:5432)/fndeck?sslmode=disable")
	t.Setenv("GF_DATABASE_DEFAULT_MAX_OPEN", "")
	t.Setenv("GF_DATABASE_DEFAULT_MAX_IDLE", "")
	t.Setenv("GF_DATABASE_DEFAULT_MAX_LIFETIME", "")
	t.Setenv("GF_DATABASE_DEFAULT_MAX_IDLE_TIME", "")

	node, ok := BuildConfigNodeFromEnv()
	if !ok {
		t.Fatalf("期望返回有效配置节点")
	}
	if node.MaxOpenConnCount != defaultDBMaxOpen {
		t.Fatalf("默认 MaxOpenConnCount = %d，期望 %d", node.MaxOpenConnCount, defaultDBMaxOpen)
	}
	if node.MaxIdleConnCount != defaultDBMaxIdle {
		t.Fatalf("默认 MaxIdleConnCount = %d，期望 %d", node.MaxIdleConnCount, defaultDBMaxIdle)
	}
	if node.MaxConnLifeTime != defaultDBMaxLifeTime {
		t.Fatalf("默认 MaxConnLifeTime = %v，期望 %v", node.MaxConnLifeTime, defaultDBMaxLifeTime)
	}
	if node.MaxIdleConnTime != defaultDBMaxIdleTime {
		t.Fatalf("默认 MaxIdleConnTime = %v，期望 %v", node.MaxIdleConnTime, defaultDBMaxIdleTime)
	}
}

func TestBuildConfigNodeFromEnvOverridesAndClamp(t *testing.T) {
	t.Setenv("GF_DATABASE_DEFAULT_LINK", "pgsql:fndeck:secret@tcp(127.0.0.1:5432)/fndeck?sslmode=disable")
	t.Setenv("GF_DATABASE_DEFAULT_MAX_OPEN", "12")
	t.Setenv("GF_DATABASE_DEFAULT_MAX_IDLE", "30")
	t.Setenv("GF_DATABASE_DEFAULT_MAX_LIFETIME", "10m")
	t.Setenv("GF_DATABASE_DEFAULT_MAX_IDLE_TIME", "90")

	node, ok := BuildConfigNodeFromEnv()
	if !ok {
		t.Fatalf("期望返回有效配置节点")
	}
	if node.MaxOpenConnCount != 12 {
		t.Fatalf("MaxOpenConnCount = %d，期望 12", node.MaxOpenConnCount)
	}
	if node.MaxIdleConnCount != 12 {
		t.Fatalf("MaxIdleConnCount 应被夹紧至 MaxOpen=12，实际 %d", node.MaxIdleConnCount)
	}
	if node.MaxConnLifeTime != 10*time.Minute {
		t.Fatalf("MaxConnLifeTime = %v，期望 10m", node.MaxConnLifeTime)
	}
	if node.MaxIdleConnTime != 90*time.Second {
		t.Fatalf("MaxIdleConnTime = %v，期望 90s", node.MaxIdleConnTime)
	}
}

func TestBuildConfigNodeFromEnvEmptyLink(t *testing.T) {
	t.Setenv("GF_DATABASE_DEFAULT_LINK", "   ")
	if _, ok := BuildConfigNodeFromEnv(); ok {
		t.Fatalf("未配置连接串时不应返回有效节点")
	}
}
