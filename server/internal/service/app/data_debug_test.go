package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	datav1 "github.com/ayflying/fndeck/server/api/data/v1"
)

func TestClampWebKVLimit(t *testing.T) {
	cases := []struct {
		in   int
		want int
	}{
		{-10, WebKVListMaxLimit},
		{0, WebKVListMaxLimit},
		{1, 1},
		{20, 20},
		{50, 50},
		{51, WebKVListMaxLimit},
		{500, WebKVListMaxLimit},
	}
	for _, tc := range cases {
		if got := ClampWebKVLimit(tc.in); got != tc.want {
			t.Fatalf("ClampWebKVLimit(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestTrimKVPreviewItems_CountAndLargeValue(t *testing.T) {
	items := make([]datav1.KVItem, 0, 55)
	for i := 0; i < 55; i++ {
		val := json.RawMessage(`{"ok":true}`)
		if i == 3 {
			// 构造一条 4KB 的超大 JSON 值，验证会被截断并记录在 truncatedKeys 中
			val = json.RawMessage(fmt.Sprintf(`{"payload":"%s"}`, strings.Repeat("a", 4096)))
		}
		items = append(items, datav1.KVItem{
			Key:   fmt.Sprintf("k:%03d", i),
			Value: val,
		})
	}

	out, truncated, truncatedKeys := TrimKVPreviewItems(items, 500)
	if !truncated {
		t.Fatalf("expected truncated=true when input has 55 items")
	}
	if len(out) != WebKVListMaxLimit {
		t.Fatalf("expected %d items, got %d", WebKVListMaxLimit, len(out))
	}
	if len(truncatedKeys) != 1 || truncatedKeys[0] != "k:003" {
		t.Fatalf("expected truncatedKeys=[k:003], got %v", truncatedKeys)
	}
	if !json.Valid(out[3].Value) {
		t.Fatalf("truncated preview must remain valid JSON, got %s", string(out[3].Value))
	}
	if !strings.Contains(string(out[3].Value), "列表预览已截断") {
		t.Fatalf("expected preview hint in truncated value, got %s", string(out[3].Value))
	}
	// 普通小值保持原样不被改动
	if string(out[0].Value) != `{"ok":true}` {
		t.Fatalf("small value should stay intact, got %s", string(out[0].Value))
	}
}

func TestTrimKVPreviewItems_NotTruncatedUnderLimit(t *testing.T) {
	items := []datav1.KVItem{
		{Key: "a", Value: json.RawMessage(`1`)},
		{Key: "b", Value: json.RawMessage(`"hello"`)},
	}
	out, truncated, truncatedKeys := TrimKVPreviewItems(items, 50)
	if truncated {
		t.Fatalf("expected truncated=false for 2 items")
	}
	if len(out) != 2 {
		t.Fatalf("expected 2 items, got %d", len(out))
	}
	if len(truncatedKeys) != 0 {
		t.Fatalf("expected no truncatedKeys, got %v", truncatedKeys)
	}
}
