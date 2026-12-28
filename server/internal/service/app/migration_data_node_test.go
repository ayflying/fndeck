package app

import "testing"

func TestShouldRefreshDirectEnvOnDataMigration(t *testing.T) {
	// 开启 PG 直连且已有活跃版本时，无论应用当前是否处于休眠态，迁移 PG 后都必须刷新容器 DATABASE_URL 与出网放行规则
	if !shouldRefreshDirectEnvOnDataMigration(true, 171, true) {
		t.Fatalf("PG 迁移且允许直连时必须刷新容器环境")
	}
	// 仅迁移 Redis 或未开启 PG 直连或尚未发版时无需刷新容器
	if shouldRefreshDirectEnvOnDataMigration(false, 171, true) {
		t.Fatalf("未迁移 PG 时不应触发 PG 直连环境刷新")
	}
	if shouldRefreshDirectEnvOnDataMigration(true, 0, true) {
		t.Fatalf("尚未发布活跃版本的应用无需刷新容器")
	}
	if shouldRefreshDirectEnvOnDataMigration(true, 171, false) {
		t.Fatalf("未开启 PG 直连（纯 HTTP SQL 代理）无需刷新容器")
	}
}
