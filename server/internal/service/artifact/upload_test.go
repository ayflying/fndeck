package artifact

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"testing"
	"time"
)

func buildTestTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{
			Name:     name,
			Mode:     0o644,
			Size:     int64(len(content)),
			Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatalf("写 tar 头失败: %v", err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatalf("写 tar 内容失败: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func buildTestZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		fw, err := zw.Create(name)
		if err != nil {
			t.Fatalf("创建 zip 条目失败: %v", err)
		}
		if _, err = fw.Write(content); err != nil {
			t.Fatalf("写 zip 内容失败: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUploadTicketSignVerifyAndIsolation(t *testing.T) {
	t.Setenv("FNDECK_JWT_SECRET", "unit-test-upload-secret")

	ticket, err := IssueUploadTicket(5, UploadTargetCode, 5*time.Minute)
	if err != nil {
		t.Fatalf("签发上传凭证失败: %v", err)
	}
	if _, err = VerifyUploadID(5, UploadTargetCode, ticket.UploadID); err != nil {
		t.Fatalf("合法凭证校验应通过，实际失败: %v", err)
	}
	// 跨应用越权必须拒绝
	if _, err = VerifyUploadID(6, UploadTargetCode, ticket.UploadID); err == nil {
		t.Fatalf("跨应用使用 upload_id 必须被拒绝")
	}
	// 跨 target 混用（code 凭证用于 static）必须拒绝
	if _, err = VerifyUploadID(5, UploadTargetStatic, ticket.UploadID); err == nil {
		t.Fatalf("跨 target 使用 upload_id 必须被拒绝")
	}
	// 伪造/篡改签名必须拒绝
	if _, err = VerifyUploadID(5, UploadTargetCode, ticket.UploadID+"0"); err == nil {
		t.Fatalf("篡改签名必须被拒绝")
	}
}

func TestSaveLoadExtractAndConsumeUploadArchives(t *testing.T) {
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())
	t.Setenv("FNDECK_JWT_SECRET", "unit-test-upload-secret")
	ResetDefaultStore()
	defer ResetDefaultStore()

	ctx := context.Background()
	svc := New()

	// 1. 测试 .tar.gz 上传、单一顶层目录自动剥离、二进制字节无损保留与包内 package.json 自动识别依赖哈希
	binPayload := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00} // WASM 魔数
	tarRaw := buildTestTarGz(t, map[string][]byte{
		"server/index.ts":      []byte("export default { fetch() { return new Response('ok'); } };"),
		"server/package.json":  []byte(`{"dependencies":{"zod":"^3.23.0"}}`),
		"server/bin/demo.wasm": binPayload,
		"server/.DS_Store":     []byte("junk"),
	})

	ticket, err := IssueUploadTicket(11, UploadTargetCode, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := svc.SaveUploadedArchive(ctx, 11, UploadTargetCode, ticket.UploadID, tarRaw)
	if err != nil {
		t.Fatalf("保存 tar.gz 上传包失败: %v", err)
	}
	if receipt.Format != "tar.gz" || receipt.SizeBytes != int64(len(tarRaw)) {
		t.Fatalf("上传回执异常: %+v", receipt)
	}

	loaded, relPath, err := svc.LoadUploadedArchive(ctx, 11, UploadTargetCode, ticket.UploadID)
	if err != nil {
		t.Fatalf("读取临时上传包失败: %v", err)
	}
	extracted, err := ExtractArchiveFiles(loaded, true, "")
	if err != nil {
		t.Fatalf("解压 tar.gz 失败: %v", err)
	}
	if _, hasDS := extracted[".DS_Store"]; hasDS {
		t.Fatalf(".DS_Store 应被自动过滤")
	}
	if !bytes.Equal(extracted["bin/demo.wasm"], binPayload) {
		t.Fatalf("二进制文件解压后字节不匹配")
	}

	bundle, err := svc.SaveCodeBundleBytes(11, 1, "bun", extracted, "", "")
	if err != nil {
		t.Fatalf("打包代码包失败: %v", err)
	}
	if bundle.EntryFile != "index.ts" {
		t.Fatalf("Bun 默认入口应识别为 index.ts，实际=%q", bundle.EntryFile)
	}
	if bundle.DepsHash == "" {
		t.Fatalf("归档根目录已含 package.json 时应自动计算 DepsHash")
	}

	svc.DeleteUploadedArchive(ctx, relPath)
	if _, _, err = svc.LoadUploadedArchive(ctx, 11, UploadTargetCode, ticket.UploadID); err == nil {
		t.Fatalf("临时上传包焚毁后不应再次读取成功")
	}

	// 2. 测试 .zip 上传与 preservePrefix（显式指定 entry="src/index.ts" 时不应剥离 src/）
	zipRaw := buildTestZip(t, map[string][]byte{
		"src/index.ts":  []byte("export default { fetch() { return new Response('src'); } };"),
		"src/helper.ts": []byte("export const n = 1;"),
	})
	keepSrc, err := ExtractArchiveFiles(zipRaw, true, "src/index.ts")
	if err != nil {
		t.Fatalf("解压 zip 失败: %v", err)
	}
	if _, ok := keepSrc["src/index.ts"]; !ok {
		t.Fatalf("指定 preservePrefix=src/index.ts 时应保留 src/ 前缀，实际键=%v", keepSrc)
	}
	stripDist, err := ExtractArchiveFiles(zipRaw, true, "")
	if err != nil {
		t.Fatalf("剥离顶层目录解压 zip 失败: %v", err)
	}
	if _, ok := stripDist["index.ts"]; !ok {
		t.Fatalf("未指定 preservePrefix 时应剥离单一包裹目录，实际键=%v", stripDist)
	}

	// 3. 非压缩包内容必须拒绝
	if _, err = DetectArchiveFormat([]byte("plain text not an archive")); err == nil {
		t.Fatalf("普通文本不应被识别为合法压缩包")
	}
}
