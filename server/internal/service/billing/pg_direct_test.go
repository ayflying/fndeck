package billing

import (
	"context"
	"testing"
)

func TestCalcPGDirectUnits(t *testing.T) {
	cases := []struct {
		name       string
		deltaRead  int64
		deltaWrite int64
		wantRU     int64
		wantWU     int64
	}{
		{"zero", 0, 0, 0, 0},
		{"negative_clamped", -10, -5, 0, 0},
		{"single_row_minimum_1_unit", 1, 1, 1, 1},
		{"exact_boundaries", 100, 10, 1, 1},
		{"ceil_rounding", 101, 11, 2, 2},
		{"bulk_workload", 1250, 235, 13, 24},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ru, wu := CalcPGDirectUnits(tc.deltaRead, tc.deltaWrite)
			if ru != tc.wantRU || wu != tc.wantWU {
				t.Fatalf("CalcPGDirectUnits(%d,%d) = (%d,%d), want (%d,%d)",
					tc.deltaRead, tc.deltaWrite, ru, wu, tc.wantRU, tc.wantWU)
			}
		})
	}
}

func TestComputePGStatDelta(t *testing.T) {
	// 首次采样只建基线，不回溯计费
	r, w := ComputePGStatDelta(PGStatCounters{}, PGStatCounters{ReadTups: 9000, WriteTups: 500}, false)
	if r != 0 || w != 0 {
		t.Fatalf("首次采样应返回 (0,0)，实际 (%d,%d)", r, w)
	}

	// 正常增量
	r, w = ComputePGStatDelta(PGStatCounters{ReadTups: 1000, WriteTups: 200}, PGStatCounters{ReadTups: 1350, WriteTups: 245}, true)
	if r != 350 || w != 45 {
		t.Fatalf("正常增量计算异常: got=(%d,%d) want=(350,45)", r, w)
	}

	// PG 重启或 pg_stat_reset 后计数器回退，按重启后最新累计数计量
	r, w = ComputePGStatDelta(PGStatCounters{ReadTups: 5000, WriteTups: 800}, PGStatCounters{ReadTups: 120, WriteTups: 15}, true)
	if r != 120 || w != 15 {
		t.Fatalf("PG 计数器回退场景计算异常: got=(%d,%d) want=(120,15)", r, w)
	}
}

func TestSubtractHTTPSQLOffset(t *testing.T) {
	ru, wu := SubtractHTTPSQLOffset(10, 8, 12, 5)
	if ru != 0 || wu != 3 {
		t.Fatalf("扣除 HTTP SQL 抵扣量异常: got=(%d,%d) want=(0,3)", ru, wu)
	}
	ru, wu = SubtractHTTPSQLOffset(20, 4, 0, 0)
	if ru != 20 || wu != 4 {
		t.Fatalf("零抵扣量场景异常: got=(%d,%d) want=(20,4)", ru, wu)
	}
}

func TestMeterHTTPSQLOffsetMemoryRoundTrip(t *testing.T) {
	ctx := context.Background()
	m := NewMeter()
	const appID int64 = 987654

	m.RecordHTTPSQLUsage(ctx, appID, 3, 2)
	m.RecordHTTPSQLUsage(ctx, appID, 4, 1)

	ru, wu := m.consumeHTTPSQLUsage(ctx, appID)
	if ru != 7 || wu != 3 {
		t.Fatalf("首次消费 HTTP SQL 抵扣桶异常: got=(%d,%d) want=(7,3)", ru, wu)
	}
	// 二次消费应已清零
	ru2, wu2 := m.consumeHTTPSQLUsage(ctx, appID)
	if ru2 != 0 || wu2 != 0 {
		t.Fatalf("消费后应已清零: got=(%d,%d)", ru2, wu2)
	}
}
