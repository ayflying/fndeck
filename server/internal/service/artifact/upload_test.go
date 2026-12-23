package artifact

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

func TestChunkedUploadSaveMergeAndCleanup(t *testing.T) {
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())
	t.Setenv("FNDECK_JWT_SECRET", "unit-test-chunked-secret")
	ResetDefaultStore()
	defer ResetDefaultStore()

	ctx := context.Background()
	svc := New()

	// 构造稍大的 zip 压缩包并拆分为 3 个分片
	payload := bytes.Repeat([]byte("hello-chunked-upload;with;semicolons;"), 400)
	zipRaw := buildTestZip(t, map[string][]byte{
		"dist/index.html": []byte("<h1>chunked ok</h1>"),
		"dist/bundle.js":  payload,
	})
	if len(zipRaw) < 30 {
		t.Fatalf("测试 zip 体积过小: %d", len(zipRaw))
	}
	cut1 := len(zipRaw) / 3
	cut2 := (len(zipRaw) * 2) / 3
	p1 := zipRaw[:cut1]
	p2 := zipRaw[cut1:cut2]
	p3 := zipRaw[cut2:]

	ticket, err := IssueUploadTicket(22, UploadTargetStatic, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	// 1. 乱序上传分片 3 与分片 1，缺分片 2 时合并必须失败
	if _, err = svc.SaveUploadPart(ctx, 22, UploadTargetStatic, ticket.UploadID, 3, p3); err != nil {
		t.Fatalf("上传分片 3 失败: %v", err)
	}
	if _, err = svc.SaveUploadPart(ctx, 22, UploadTargetStatic, ticket.UploadID, 1, p1); err != nil {
		t.Fatalf("上传分片 1 失败: %v", err)
	}
	if _, err = svc.CompleteChunkedUpload(ctx, 22, UploadTargetStatic, ticket.UploadID, 3, ""); err == nil {
		t.Fatalf("缺少第 2 个分片时必须拒绝合并")
	}

	// 2. 分片 2 先传错误字节，再重传正确字节（验证幂等覆盖）
	if _, err = svc.SaveUploadPart(ctx, 22, UploadTargetStatic, ticket.UploadID, 2, []byte("bad-part-data")); err != nil {
		t.Fatalf("首次上传分片 2 失败: %v", err)
	}
	if _, err = svc.SaveUploadPart(ctx, 22, UploadTargetStatic, ticket.UploadID, 2, p2); err != nil {
		t.Fatalf("重传覆盖分片 2 失败: %v", err)
	}

	// 3. 传错误 SHA-256 时必须拒绝合并且不破坏分片
	if _, err = svc.CompleteChunkedUpload(ctx, 22, UploadTargetStatic, ticket.UploadID, 3, "0000000000000000000000000000000000000000000000000000000000000000"); err == nil {
		t.Fatalf("SHA-256 不匹配时必须拒绝合并")
	}

	// 4. 传入正确 SHA-256 完成合并，并验证合并结果无损且所有分片文件已自动清理
	sum := sha256.Sum256(zipRaw)
	wantSHA := hex.EncodeToString(sum[:])
	receipt, err := svc.CompleteChunkedUpload(ctx, 22, UploadTargetStatic, ticket.UploadID, 3, wantSHA)
	if err != nil {
		t.Fatalf("分片合并失败: %v", err)
	}
	if receipt.Format != "zip" || receipt.SizeBytes != int64(len(zipRaw)) || receipt.SHA256 != wantSHA || receipt.TotalParts != 3 {
		t.Fatalf("分片合并回执不符: %+v", receipt)
	}

	loaded, relPath, err := svc.LoadUploadedArchive(ctx, 22, UploadTargetStatic, ticket.UploadID)
	if err != nil {
		t.Fatalf("读取合并后的归档失败: %v", err)
	}
	if !bytes.Equal(loaded, zipRaw) {
		t.Fatalf("合并后的归档字节与原文件不一致: got=%d want=%d", len(loaded), len(zipRaw))
	}

	// 验证 3 个临时分片对象均已被清理
	for i := 1; i <= 3; i++ {
		if _, getErr := DefaultStore().Get(ctx, buildUploadPartRelPath(relPath, i)); getErr == nil {
			t.Fatalf("分片 %d 在合并成功后应被立即清理", i)
		}
	}

	files, err := ExtractArchiveFiles(loaded, true, "")
	if err != nil || !bytes.Equal(files["bundle.js"], payload) {
		t.Fatalf("合并后解压校验失败: err=%v len=%d", err, len(files["bundle.js"]))
	}
}

func TestChunkedUploadRawFile(t *testing.T) {
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())
	t.Setenv("FNDECK_ENCRYPTION_KEY", "test-upload-file-key-32bytes!!")
	ResetDefaultStore()
	defer ResetDefaultStore()

	ctx := context.Background()
	svc := New()
	ticket, err := IssueUploadTicket(33, UploadTargetFile, DefaultUploadTTL)
	if err != nil {
		t.Fatalf("签发普通大文件上传凭证失败: %v", err)
	}
	rawData := append(bytes.Repeat([]byte("RAW-BINARY-BLOCK-"), 4000), []byte{0x00, 0xFF, 0x10}...)
	half := len(rawData) / 2
	if _, err = svc.SaveUploadPart(ctx, 33, UploadTargetFile, ticket.UploadID, 1, rawData[:half]); err != nil {
		t.Fatalf("上传分片 1 失败: %v", err)
	}
	if _, err = svc.SaveUploadPart(ctx, 33, UploadTargetFile, ticket.UploadID, 2, rawData[half:]); err != nil {
		t.Fatalf("上传分片 2 失败: %v", err)
	}
	receipt, err := svc.CompleteChunkedUpload(ctx, 33, UploadTargetFile, ticket.UploadID, 2, "")
	if err != nil {
		t.Fatalf("普通大文件分片合并失败: %v", err)
	}
	if receipt.Format != "raw" || receipt.SizeBytes != int64(len(rawData)) {
		t.Fatalf("普通大文件合并回执不符: %+v", receipt)
	}
	loaded, relPath, err := svc.LoadUploadedArchive(ctx, 33, UploadTargetFile, ticket.UploadID)
	if err != nil || !bytes.Equal(loaded, rawData) {
		t.Fatalf("读取合并后的普通大文件失败或内容不符: err=%v len=%d", err, len(loaded))
	}
	svc.DeleteUploadedArchive(ctx, relPath)
}
