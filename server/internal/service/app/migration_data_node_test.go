package app

import (
	"testing"

	"github.com/ayflying/fndeck/server/internal/consts"
	"github.com/ayflying/fndeck/server/internal/model/entity"
)

func TestValidateDataNodeMigrationPair(t *testing.T) {
	pg16 := &entity.DataNodes{
		Id:         8,
		PoolId:     1,
		Name:       "fndeck-fndeck_apps",
		EngineType: consts.DataEnginePG,
		Status:     consts.NodeStatusOnline,
	}
	pg19SamePool := &entity.DataNodes{
		Id:         12,
		PoolId:     1,
		Name:       "fndeck-pg19",
		EngineType: consts.DataEnginePG,
		Status:     consts.NodeStatusOnline,
	}
	pg19OtherPool := &entity.DataNodes{
		Id:         13,
		PoolId:     2,
		Name:       "fndeck-pg19-other",
		EngineType: consts.DataEnginePG,
		Status:     consts.NodeStatusOnline,
	}
	pg19Draining := &entity.DataNodes{
		Id:         14,
		PoolId:     1,
		Name:       "fndeck-pg19-draining",
		EngineType: consts.DataEnginePG,
		Status:     consts.NodeStatusDraining,
	}
	redisNode := &entity.DataNodes{
		Id:         9,
		PoolId:     3,
		Name:       "redis-kv-01",
		EngineType: consts.DataEngineRedis,
		Status:     consts.NodeStatusOnline,
	}

	// 同数据池 PG16 -> PG19：合法
	if err := ValidateDataNodeMigrationPair(pg16, pg19SamePool); err != nil {
		t.Fatalf("expected same-pool PG migration to pass, got %v", err)
	}
	// 跨数据池同引擎 PG -> PG：合法
	if err := ValidateDataNodeMigrationPair(pg16, pg19OtherPool); err != nil {
		t.Fatalf("expected cross-pool same-engine PG migration to pass, got %v", err)
	}
	// 同节点自身迁移：拒绝
	if err := ValidateDataNodeMigrationPair(pg16, pg16); err == nil {
		t.Fatalf("expected same-node migration to fail")
	}
	// 跨引擎 PG -> Redis：拒绝
	if err := ValidateDataNodeMigrationPair(pg16, redisNode); err == nil {
		t.Fatalf("expected cross-engine migration to fail")
	}
	// 目标处于 draining/offline：拒绝
	if err := ValidateDataNodeMigrationPair(pg16, pg19Draining); err == nil {
		t.Fatalf("expected draining target migration to fail")
	}
	// 源节点或目标节点为空：拒绝
	if err := ValidateDataNodeMigrationPair(nil, pg19SamePool); err == nil {
		t.Fatalf("expected nil source node to fail")
	}
	if err := ValidateDataNodeMigrationPair(pg16, nil); err == nil {
		t.Fatalf("expected nil target node to fail")
	}
}
