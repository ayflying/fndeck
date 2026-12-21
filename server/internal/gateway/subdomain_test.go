package gateway

import "testing"

func TestExtractAndSplitSubdomainCandidates(t *testing.T) {
	// 新版单级横杠格式：ceshi-ayflying.fn.yunloli.cn
	prefix, ok := ExtractSubdomainPrefix("ceshi-ayflying.fn.yunloli.cn:18000", "fn.yunloli.cn")
	if !ok || prefix != "ceshi-ayflying" {
		t.Fatalf("提取单级横杠前缀失败: ok=%v prefix=%q", ok, prefix)
	}
	cands := SplitSubdomainCandidates(prefix)
	if len(cands) != 1 || cands[0].AppSlug != "ceshi" || cands[0].WsSlug != "ayflying" {
		t.Fatalf("单横杠切分异常: %+v", cands)
	}

	// 多横杠前缀（应用与空间名自身带横杠）：应枚举全部合法切分点
	multi := SplitSubdomainCandidates("my-blog-my-team")
	if len(multi) != 3 {
		t.Fatalf("期望 3 组切分候选，实际 %d: %+v", len(multi), multi)
	}
	foundExpected := false
	for _, c := range multi {
		if c.AppSlug == "my-blog" && c.WsSlug == "my-team" {
			foundExpected = true
			break
		}
	}
	if !foundExpected {
		t.Fatalf("未包含 (my-blog, my-team) 候选: %+v", multi)
	}

	// 兼容旧版两级点号格式：score-board.alice.fn.local.test
	appSlug, wsSlug, matched := ParseSubdomainHost("score-board.alice.fn.local.test", "fn.local.test")
	if !matched || appSlug != "score-board" || wsSlug != "alice" {
		t.Fatalf("旧两级格式兼容解析失败: matched=%v app=%q ws=%q", matched, appSlug, wsSlug)
	}

	// 根域名不应被当作子域名拦截
	if _, matchedRoot := ExtractSubdomainPrefix("fn.yunloli.cn", "fn.yunloli.cn"); matchedRoot {
		t.Fatalf("根域名不应匹配子域名路由")
	}
}
