package app

import "testing"

func TestSafeHubURLRejectsContainerOnlyAddresses(t *testing.T) {
	for _, raw := range []string{"http://hub:8000", "http://localhost:8000", "http://127.0.0.1:8000", "hub:8000"} {
		if got := safeHubURL(raw); got != "" {
			t.Fatalf("safeHubURL(%q) = %q, want rejected", raw, got)
		}
	}
}

func TestSafeHubURLKeepsPublicAddress(t *testing.T) {
	const want = "https://fn.yunloli.cn"
	if got := safeHubURL(want + "/"); got != want {
		t.Fatalf("safeHubURL() = %q, want %q", got, want)
	}
}

func TestExtractHostPortsFromDSN(t *testing.T) {
	got := extractHostPortsFromDSN("redis://:secret@10.7.107.102:16380,10.7.166.87:16380/0", 6379)
	if len(got) != 2 || got[0] != "10.7.107.102:16380" || got[1] != "10.7.166.87:16380" {
		t.Fatalf("Redis Cluster 逗号分隔节点解析不符: %+v", got)
	}

	got2 := extractHostPortsFromDSN("redis://10.7.107.102:6380,redis://10.7.166.87:6380", 6379)
	if len(got2) != 2 || got2[0] != "10.7.107.102:6380" || got2[1] != "10.7.166.87:6380" {
		t.Fatalf("多 URI Redis Cluster 解析不符: %+v", got2)
	}

	got3 := extractHostPortsFromDSN("postgres://u:p@10.7.107.102:15435/fndeck_apps?sslmode=disable", 5432)
	if len(got3) != 1 || got3[0] != "10.7.107.102:15435" {
		t.Fatalf("PG 单节点解析不符: %+v", got3)
	}
}
