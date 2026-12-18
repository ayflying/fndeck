package pgschema

import "testing"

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
