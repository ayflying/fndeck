package artifact

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestDecodeInlineFileContent(t *testing.T) {
	// 1. 普通文本直接按原文保存
	plain, err := DecodeInlineFileContent("index.mjs", "export default { fetch() { return new Response('ok'); } };")
	if err != nil {
		t.Fatalf("普通文本不应报错: %v", err)
	}
	if string(plain) != "export default { fetch() { return new Response('ok'); } };" {
		t.Fatalf("普通文本结果不符: %q", string(plain))
	}

	// 2. 合法 base64: 前缀自动还原为原始字节（文本与二进制均可）
	rawBin := []byte{0x52, 0x49, 0x46, 0x46, 0x00, 0x01, 0x02}
	gotBin, err := DecodeInlineFileContent("ui/logo.webp", "base64:"+base64.StdEncoding.EncodeToString(rawBin))
	if err != nil {
		t.Fatalf("合法 base64 二进制解码失败: %v", err)
	}
	if !bytes.Equal(gotBin, rawBin) {
		t.Fatalf("解码字节不符: got=%v want=%v", gotBin, rawBin)
	}

	// 3. 空 base64: 必须拒绝，防止把空占位写入归档
	if _, err := DecodeInlineFileContent("assets/index.js", "base64:"); err == nil {
		t.Fatalf("空 base64: 应返回校验错误")
	}
	if _, err := DecodeInlineFileContent("assets/index.js", "base64:   \n"); err == nil {
		t.Fatalf("纯空白 base64: 应返回校验错误")
	}

	// 4. 非法 base64 编码必须拒绝
	if _, err := DecodeInlineFileContent("assets/index.js", "base64:!!!not-base64!!!"); err == nil {
		t.Fatalf("非法 base64 应返回校验错误")
	}
}

func TestSaveCodeBundleDecodesBase64Prefix(t *testing.T) {
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())
	if err := ApplyDynamicS3Config(S3Config{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ResetDefaultStore)

	svc := New()
	rawJS := "console.log('hello');\n"
	rawImg := []byte{0, 1, 2, 255}
	bundle, err := svc.SaveCodeBundle(10, 1, "bun", map[string]string{
		"index.js":     "base64:" + base64.StdEncoding.EncodeToString([]byte(rawJS)),
		"ui/icon.webp": "base64:" + base64.StdEncoding.EncodeToString(rawImg),
	}, "", "index.js")
	if err != nil {
		t.Fatalf("SaveCodeBundle 解码 base64: 前缀失败: %v", err)
	}
	rawArchive, err := svc.ReadBundle(bundle.RelPath)
	if err != nil {
		t.Fatal(err)
	}
	extracted, err := ExtractArchiveFiles(rawArchive, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if string(extracted["index.js"]) != rawJS {
		t.Fatalf("归档内 index.js 应还原为原文，实际=%q", string(extracted["index.js"]))
	}
	if !bytes.Equal(extracted["ui/icon.webp"], rawImg) {
		t.Fatalf("归档内 ui/icon.webp 应还原为原始字节，实际=%v", extracted["ui/icon.webp"])
	}

	// 提交空 base64: 必须被拦截
	if _, err := svc.SaveCodeBundle(10, 2, "bun", map[string]string{
		"index.js": "base64:",
	}, "", "index.js"); err == nil {
		t.Fatalf("SaveCodeBundle 应拒绝空 base64: 占位文件")
	}
}
