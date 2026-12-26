package workspace

import "testing"

func TestMaskEmail(t *testing.T) {
	cases := map[string]string{
		"alice@example.com": "al***@example.com",
		"ab@example.com":    "a***@example.com",
		"a@example.com":     "*@example.com",
		"安阳@fn.yunloli.cn":  "安***@fn.yunloli.cn",
		"not-an-email":      "not-an-email",
	}
	for in, want := range cases {
		if got := MaskEmail(in); got != want {
			t.Fatalf("MaskEmail(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEscapeLikeKeyword(t *testing.T) {
	got := escapeLikeKeyword(`a%b_c\d`)
	want := `a\%b\_c\\d`
	if got != want {
		t.Fatalf("escapeLikeKeyword() = %q, want %q", got, want)
	}
}
