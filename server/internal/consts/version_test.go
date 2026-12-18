package consts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionMatchesRootFile(t *testing.T) {
	// 从 server/internal/consts 向上三级定位仓库根目录 VERSION 文件
	rootVersionPath := filepath.Join("..", "..", "..", "VERSION")
	raw, err := os.ReadFile(rootVersionPath)
	if err != nil {
		t.Fatalf("读取根目录 VERSION 失败: %v", err)
	}
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		t.Fatalf("VERSION 文件包含 UTF-8 BOM，必须使用无 BOM 编码")
	}
	want := strings.TrimSpace(string(raw))
	if got := CurrentVersion(); got != want {
		t.Fatalf("consts.Version(%q) 与根目录 VERSION(%q) 不一致", got, want)
	}
}
