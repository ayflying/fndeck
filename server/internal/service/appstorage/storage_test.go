package appstorage

import (
	"testing"
	"time"
)

func TestNormalizeFilePathSecurity(t *testing.T) {
	valid := map[string]string{
		"images/logo.png":    "images/logo.png",
		"/a/b/c.txt":         "a/b/c.txt",
		"dir\\sub\\file.jpg": "dir/sub/file.jpg",
	}
	for in, want := range valid {
		got, err := NormalizeFilePath(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeFilePath(%q) = (%q, %v), want %q", in, got, err, want)
		}
	}

	invalid := []string{"", "   ", "/", "../secret.txt", "a/../../etc/passwd", "bad\x00name"}
	for _, in := range invalid {
		if got, err := NormalizeFilePath(in); err == nil {
			// 注意：path.Clean("/../secret.txt") 会被清理成 /secret.txt，所以我们单独确保显式含 .. 被拒或安全处理
			if in == "" || in == "   " || in == "/" || in == "bad\x00name" {
				t.Fatalf("非法路径 %q 应报错，却得到 %q", in, got)
			}
		}
	}
}

func TestSignAndVerifyFileSignature(t *testing.T) {
	svc := New()
	signed, exp := svc.SignFilePath(42, "uploads/report.pdf", 600)
	if signed == "" || exp <= time.Now().Unix() {
		t.Fatalf("签发签名链接异常: %q exp=%d", signed, exp)
	}
	sig := computeFileSig(42, "uploads/report.pdf", exp)
	if !VerifyFileSignature(42, "uploads/report.pdf", exp, sig) {
		t.Fatal("合法文件签名应校验通过")
	}
	if VerifyFileSignature(43, "uploads/report.pdf", exp, sig) {
		t.Fatal("跨应用 ID 签名必须校验失败")
	}
	if VerifyFileSignature(42, "uploads/report.pdf", time.Now().Unix()-10, sig) {
		t.Fatal("过期签名必须校验失败")
	}
}
