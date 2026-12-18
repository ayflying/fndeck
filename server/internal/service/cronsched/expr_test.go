package cronsched

import (
	"testing"
	"time"
)

func TestParseAndMatchCronExpr(t *testing.T) {
	expr, err := ParseExpr("*/5 9-17 * * 1-5")
	if err != nil {
		t.Fatalf("unexpected parse err: %v", err)
	}
	// 2026-12-18 是周五
	hit := time.Date(2026, 12, 18, 10, 15, 0, 0, time.UTC)
	if !expr.Matches(hit) {
		t.Fatalf("expected %v to match", hit)
	}
	missMin := time.Date(2026, 12, 18, 10, 16, 0, 0, time.UTC)
	if expr.Matches(missMin) {
		t.Fatalf("expected %v not to match", missMin)
	}
	// 周六不命中
	missWeekend := time.Date(2026, 12, 19, 10, 15, 0, 0, time.UTC)
	if expr.Matches(missWeekend) {
		t.Fatalf("expected weekend %v not to match", missWeekend)
	}

	// @hourly 预设别名
	hourly, err := ParseExpr("@hourly")
	if err != nil {
		t.Fatalf("unexpected @hourly err: %v", err)
	}
	if !hourly.Matches(time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("expected @hourly match on :00")
	}
	if hourly.Matches(time.Date(2026, 12, 18, 8, 1, 0, 0, time.UTC)) {
		t.Fatalf("expected @hourly miss on :01")
	}

	// 非法表达式拦截
	if _, err := ParseExpr("invalid cron"); err == nil {
		t.Fatalf("expected error on invalid cron")
	}
	if _, err := ParseExpr("61 * * * *"); err == nil {
		t.Fatalf("expected error on out-of-range minute")
	}
}
