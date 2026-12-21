package app

import (
	"testing"

	"github.com/ayflying/fndeck/server/internal/model/entity"
)

func TestSelectReleasesToPrune(t *testing.T) {
	makeRel := func(id int64, ver int, path string) *entity.AppReleases {
		return &entity.AppReleases{Id: id, VersionNo: ver, ArtifactPath: path}
	}

	// 不超过 5 个版本时不应删除任何记录
	small := []*entity.AppReleases{
		makeRel(5, 5, "app-1/v5.tar.gz"),
		makeRel(4, 4, "app-1/v4.tar.gz"),
		makeRel(3, 3, "app-1/v3.tar.gz"),
		makeRel(2, 2, "app-1/v2.tar.gz"),
		makeRel(1, 1, "app-1/v1.tar.gz"),
	}
	if del, _ := selectReleasesToPrune(small, 5, 5); len(del) != 0 {
		t.Fatalf("5 个以内版本不应清理，实际待删=%d", len(del))
	}

	// 7 个版本且最新 v7 在运行：应只删最旧的 v2、v1
	seven := []*entity.AppReleases{
		makeRel(7, 7, "app-1/v7.tar.gz"),
		makeRel(6, 6, "app-1/v6.tar.gz"),
		makeRel(5, 5, "app-1/v5.tar.gz"),
		makeRel(4, 4, "app-1/v4.tar.gz"),
		makeRel(3, 3, "app-1/v3.tar.gz"),
		makeRel(2, 2, "app-1/v2.tar.gz"),
		makeRel(1, 1, "app-1/v1.tar.gz"),
	}
	del, kept := selectReleasesToPrune(seven, 7, 5)
	if len(del) != 2 || del[0].VersionNo != 2 || del[1].VersionNo != 1 {
		t.Fatalf("期望删除 v2、v1，实际=%+v", del)
	}
	if _, ok := kept["app-1/v3.tar.gz"]; !ok {
		t.Fatalf("保留版本 v3 的代码包路径应记录在 kept 中")
	}

	// 回滚场景：当前活跃版本是较早的 v1，也必须被保护不被误删，应删除 v3、v2
	delRollback, keptRollback := selectReleasesToPrune(seven, 1, 5)
	if len(delRollback) != 2 || delRollback[0].VersionNo != 3 || delRollback[1].VersionNo != 2 {
		t.Fatalf("回滚活跃版本 v1 必须保留，期望删除 v3、v2，实际=%+v", delRollback)
	}
	if _, ok := keptRollback["app-1/v1.tar.gz"]; !ok {
		t.Fatalf("活跃版本 v1 代码包路径必须在 kept 中受保护")
	}
}
