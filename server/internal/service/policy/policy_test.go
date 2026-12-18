package policy

import (
	"testing"

	"github.com/ayflying/fndeck/server/internal/model/entity"
)

func TestMergeGroups_UnionAndMaxQuota(t *testing.T) {
	p := MergeGroups([]*entity.UserGroups{
		{
			Id:             1,
			QuotaJson:      `{"max_apps":5,"max_replicas":2,"max_cpu_cores":0.5,"max_memory_mb":256,"allow_custom_image":false,"allow_postgres":false}`,
			AllowedPoolIds: `[10]`,
		},
		{
			Id:             2,
			QuotaJson:      `{"max_apps":15,"max_replicas":8,"max_cpu_cores":2.0,"max_memory_mb":1024,"allow_custom_image":true,"allow_postgres":true}`,
			AllowedPoolIds: `[10, 22]`,
		},
	})

	if !p.HasGroups {
		t.Fatalf("expected HasGroups=true")
	}
	if p.MaxApps != 15 || p.MaxReplicas != 8 || p.MaxCPUCores != 2.0 || p.MaxMemoryMB != 1024 {
		t.Fatalf("unexpected merged quota: %+v", p)
	}
	if !p.AllowCustomImage || !p.AllowPostgres {
		t.Fatalf("expected boolean flags to union to true: %+v", p)
	}
	if !p.AllowedPoolIDs[10] || !p.AllowedPoolIDs[22] || p.AllowedPoolIDs[99] {
		t.Fatalf("unexpected AllowedPoolIDs: %+v", p.AllowedPoolIDs)
	}
}

func TestMergeGroups_EmptyFallsBackToDefault(t *testing.T) {
	p := MergeGroups(nil)
	if p.HasGroups {
		t.Fatalf("expected HasGroups=false")
	}
	if p.MaxApps != 20 || !p.AllowPostgres || p.AllowCustomImage {
		t.Fatalf("unexpected default policy: %+v", p)
	}
}
