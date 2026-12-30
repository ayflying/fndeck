package app

import (
	"testing"

	"github.com/ayflying/fndeck/server/internal/consts"
)

func TestResolveEffectiveAppStatus(t *testing.T) {
	cases := []struct {
		name            string
		dbStatus        string
		activeReleaseID int64
		replicas        int
		replicasKnown   bool
		want            string
	}{
		{
			name:            "休眠应用冷启动唤醒后副本大于0应实时显示running",
			dbStatus:        consts.AppStatusSleeping,
			activeReleaseID: 5,
			replicas:        1,
			replicasKnown:   true,
			want:            consts.AppStatusRunning,
		},
		{
			name:            "运行中应用收到心跳确认缩容为0应显示sleeping",
			dbStatus:        consts.AppStatusRunning,
			activeReleaseID: 5,
			replicas:        0,
			replicasKnown:   true,
			want:            consts.AppStatusSleeping,
		},
		{
			name:            "Hub刚重启尚未收到心跳观测时保持数据库running状态",
			dbStatus:        consts.AppStatusRunning,
			activeReleaseID: 5,
			replicas:        0,
			replicasKnown:   false,
			want:            consts.AppStatusRunning,
		},
		{
			name:            "迁移中状态不可被实时副本覆盖",
			dbStatus:        consts.AppStatusMigrating,
			activeReleaseID: 5,
			replicas:        1,
			replicasKnown:   true,
			want:            consts.AppStatusMigrating,
		},
		{
			name:            "异常与发布中与未发版状态均原样保留",
			dbStatus:        consts.AppStatusError,
			activeReleaseID: 5,
			replicas:        1,
			replicasKnown:   true,
			want:            consts.AppStatusError,
		},
		{
			name:            "存量纯静态托管站点（旧库running且无后端版本）应推导为static",
			dbStatus:        consts.AppStatusRunning,
			activeReleaseID: 0,
			replicas:        0,
			replicasKnown:   false,
			want:            consts.AppStatusStatic,
		},
		{
			name:            "新发布的纯静态托管站点保持static状态",
			dbStatus:        consts.AppStatusStatic,
			activeReleaseID: 0,
			replicas:        0,
			replicasKnown:   false,
			want:            consts.AppStatusStatic,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveEffectiveAppStatus(tc.dbStatus, tc.activeReleaseID, tc.replicas, tc.replicasKnown)
			if got != tc.want {
				t.Fatalf("ResolveEffectiveAppStatus(%q, %d, %d, %v) = %q, want %q",
					tc.dbStatus, tc.activeReleaseID, tc.replicas, tc.replicasKnown, got, tc.want)
			}
		})
	}
}
