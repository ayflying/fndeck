package pgschema

import (
	"context"
	"strings"
	"testing"
)

func TestTenantPoolDeterministicSelection(t *testing.T) {
	t.Setenv("FNDECK_PG_TENANT_DSNS", "postgres://u:p@pg1:5432/db1,postgres://u:p@pg2:5432/db2")
	d0, err := SelectAdminDSNForApp(2)
	if err != nil || hostAndDBOfDSN(d0) != "pg1:5432/db1" {
		t.Fatalf("appID=2 应分配到 pg1，实际=%q err=%v", d0, err)
	}
	d1, err := SelectAdminDSNForApp(3)
	if err != nil || hostAndDBOfDSN(d1) != "pg2:5432/db2" {
		t.Fatalf("appID=3 应分配到 pg2，实际=%q err=%v", d1, err)
	}
}

func TestResolveTenantExecPoolRequiresCipherAndPreservesLowPrivRole(t *testing.T) {
	if _, _, err := ResolveTenantExecPool(context.Background(), 0, "", false); err == nil {
		t.Fatal("缺少租户加密 DSN 时必须拒绝回落管理员连接池")
	}
	rewritten, err := rewriteTenantDSNHost(
		"postgres://fnd_app_1_5:pg_secret@primary-pg:5432/fndeck?search_path=app_1_5&sslmode=disable",
		"postgres://admin_super:admin_pass@replica-pg:5433/fndeck?sslmode=require",
	)
	if err != nil {
		t.Fatalf("rewriteTenantDSNHost 失败: %v", err)
	}
	if !strings.Contains(rewritten, "fnd_app_1_5:pg_secret@replica-pg:5433") {
		t.Fatalf("只读副本改写必须保留低权限租户凭据且仅替换主机: %s", rewritten)
	}
	if strings.Contains(rewritten, "admin_super") {
		t.Fatalf("只读副本连接串绝不能包含管理员账号: %s", rewritten)
	}
}
