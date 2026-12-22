package cmd

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/service/artifact"
)

func makeTinyZip(t *testing.T, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	fw, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestReadUploadedArchiveBodyRawAndMultipart(t *testing.T) {
	zipRaw := makeTinyZip(t, "dist/index.html", "<h1>ok</h1>")

	// 1. 原始 PUT 二进制流
	reqRaw := httptest.NewRequest(http.MethodPut, "/internal/deploy-uploads/x", bytes.NewReader(zipRaw))
	gotRaw, code, err := readUploadedArchiveBody(reqRaw, 0)
	if err != nil || code != http.StatusOK || !bytes.Equal(gotRaw, zipRaw) {
		t.Fatalf("原始二进制读取失败: code=%d err=%v len=%d", code, err, len(gotRaw))
	}

	// 2. multipart/form-data 上传
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, err := mw.CreateFormFile("file", "dist.zip")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(zipRaw)
	_ = mw.Close()

	reqMP := httptest.NewRequest(http.MethodPost, "/internal/deploy-uploads/x", &mpBuf)
	reqMP.Header.Set("Content-Type", mw.FormDataContentType())
	gotMP, codeMP, errMP := readUploadedArchiveBody(reqMP, 0)
	if errMP != nil || codeMP != http.StatusOK || !bytes.Equal(gotMP, zipRaw) {
		t.Fatalf("multipart 读取失败: code=%d err=%v len=%d", codeMP, errMP, len(gotMP))
	}

	// 3. 串联 SaveUploadedArchive -> LoadUploadedArchive -> ExtractArchiveFiles -> DeleteUploadedArchive
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())
	t.Setenv("FNDECK_JWT_SECRET", "cmd-upload-test-secret")
	artifact.ResetDefaultStore()
	defer artifact.ResetDefaultStore()

	ticket, err := artifact.IssueUploadTicket(99, artifact.UploadTargetStatic, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	svc := artifact.New()
	receipt, err := svc.SaveUploadedArchive(context.Background(), 99, artifact.UploadTargetStatic, ticket.UploadID, gotMP)
	if err != nil {
		t.Fatalf("SaveUploadedArchive 失败: %v", err)
	}
	b, _ := json.Marshal(receipt)
	if !bytes.Contains(b, []byte(`"format":"zip"`)) {
		t.Fatalf("回执格式不符: %s", string(b))
	}
	loaded, rel, err := svc.LoadUploadedArchive(context.Background(), 99, artifact.UploadTargetStatic, ticket.UploadID)
	if err != nil {
		t.Fatal(err)
	}
	files, err := artifact.ExtractArchiveFiles(loaded, true, "")
	if err != nil || string(files["index.html"]) != "<h1>ok</h1>" {
		t.Fatalf("解压校验失败: files=%v err=%v", files, err)
	}
	svc.DeleteUploadedArchive(context.Background(), rel)
}

func TestDeployUploadRouteWithFormUrlEncodedBinaryBody(t *testing.T) {
	// 回归测试：curl -X PUT --data-binary 默认携带 Content-Type: application/x-www-form-urlencoded，
	// 当压缩包二进制内容包含 ';' (0x3b) 字节时，路由绝不能触发 ParseForm 导致 500 报错。
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())
	t.Setenv("FNDECK_JWT_SECRET", "cmd-route-binary-secret")
	artifact.ResetDefaultStore()
	defer artifact.ResetDefaultStore()

	s := g.Server(fmt.Sprintf("test-upload-route-%d", time.Now().UnixNano()))
	s.SetAddr("127.0.0.1:0")
	s.SetDumpRouterMap(false)
	s.SetAccessLogEnabled(false)
	registerDeployUploadRoutes(s, artifact.New())
	if err := s.Start(); err != nil {
		t.Fatalf("启动测试 HTTP 服务失败: %v", err)
	}
	defer func() { _ = s.Shutdown() }()

	ticket, err := artifact.IssueUploadTicket(5, artifact.UploadTargetStatic, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	zipRaw := makeTinyZip(t, "dist/app.js", "console.log('a;b;c;d;e');;;;")
	req, err := http.NewRequest(
		http.MethodPut,
		fmt.Sprintf("http://127.0.0.1:%d/internal/deploy-uploads/%s?app_id=5&target=static", s.GetListenedPort(), ticket.UploadID),
		bytes.NewReader(zipRaw),
	)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("发送上传请求失败: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("带 form-urlencoded 头直传含分号二进制压缩包应返回 200，实际=%d", resp.StatusCode)
	}
	loaded, rel, err := artifact.New().LoadUploadedArchive(context.Background(), 5, artifact.UploadTargetStatic, ticket.UploadID)
	if err != nil {
		t.Fatalf("读取已上传归档失败: %v", err)
	}
	defer artifact.New().DeleteUploadedArchive(context.Background(), rel)
	if !bytes.Equal(loaded, zipRaw) {
		t.Fatalf("落盘归档字节与上传原文不一致: got=%d want=%d", len(loaded), len(zipRaw))
	}
}

func TestDeployUploadRouteChunkedUploadAndComplete(t *testing.T) {
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())
	t.Setenv("FNDECK_JWT_SECRET", "cmd-route-chunked-secret")
	artifact.ResetDefaultStore()
	defer artifact.ResetDefaultStore()

	s := g.Server(fmt.Sprintf("test-chunked-upload-route-%d", time.Now().UnixNano()))
	s.SetAddr("127.0.0.1:0")
	s.SetDumpRouterMap(false)
	s.SetAccessLogEnabled(false)
	registerDeployUploadRoutes(s, artifact.New())
	if err := s.Start(); err != nil {
		t.Fatalf("启动测试 HTTP 服务失败: %v", err)
	}
	defer func() { _ = s.Shutdown() }()

	ticket, err := artifact.IssueUploadTicket(8, artifact.UploadTargetStatic, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	zipRaw := makeTinyZip(t, "dist/app.js", string(bytes.Repeat([]byte("chunk;a=1;b=2;"), 300)))
	cut1 := len(zipRaw) / 3
	cut2 := (len(zipRaw) * 2) / 3
	chunks := [][]byte{zipRaw[:cut1], zipRaw[cut1:cut2], zipRaw[cut2:]}

	baseURL := fmt.Sprintf("http://127.0.0.1:%d/internal/deploy-uploads/%s?app_id=8&target=static", s.GetListenedPort(), ticket.UploadID)

	// 辅助函数：发送带 form-urlencoded 头（模拟 curl --data-binary）的 HTTP 分片上传
	sendPart := func(part int, body []byte) {
		t.Helper()
		req, rErr := http.NewRequest(http.MethodPut, fmt.Sprintf("%s&part=%d", baseURL, part), bytes.NewReader(body))
		if rErr != nil {
			t.Fatal(rErr)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, dErr := http.DefaultClient.Do(req)
		if dErr != nil {
			t.Fatalf("上传分片 %d 失败: %v", part, dErr)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("上传分片 %d 期望 200，实际=%d", part, resp.StatusCode)
		}
		var out map[string]any
		if decErr := json.NewDecoder(resp.Body).Decode(&out); decErr != nil {
			t.Fatalf("解码分片 %d 回执失败: %v", part, decErr)
		}
		if int(out["part"].(float64)) != part {
			t.Fatalf("分片回执 part 字段不符: %+v", out)
		}
	}

	// 乱序上传分片 1、分片 3、分片 2（先故意写错分片 2 再重传覆盖）
	sendPart(1, chunks[0])
	sendPart(3, chunks[2])
	sendPart(2, []byte("corrupted-chunk"))
	sendPart(2, chunks[1])

	// 先用错误的 sha256 调合并接口，必须返回 400
	badReq, _ := http.NewRequest(http.MethodPost, baseURL+"&complete=1&total_parts=3&sha256=deadbeef", nil)
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("错误 sha256 合并应返回 400，实际=%d", badResp.StatusCode)
	}

	// 再用正确的 sha256 调合并接口，必须返回 200 且内容完整可解压
	sum := sha256.Sum256(zipRaw)
	wantSHA := hex.EncodeToString(sum[:])
	okReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s&complete=1&total_parts=3&sha256=%s", baseURL, wantSHA), nil)
	okResp, err := http.DefaultClient.Do(okReq)
	if err != nil {
		t.Fatal(err)
	}
	defer okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("正确 sha256 合并应返回 200，实际=%d", okResp.StatusCode)
	}
	var receipt struct {
		OK         bool   `json:"ok"`
		Format     string `json:"format"`
		SizeBytes  int64  `json:"size_bytes"`
		SHA256     string `json:"sha256"`
		TotalParts int    `json:"total_parts"`
	}
	if err = json.NewDecoder(okResp.Body).Decode(&receipt); err != nil {
		t.Fatal(err)
	}
	if !receipt.OK || receipt.Format != "zip" || receipt.SizeBytes != int64(len(zipRaw)) || receipt.SHA256 != wantSHA || receipt.TotalParts != 3 {
		t.Fatalf("合并响应字段异常: %+v", receipt)
	}

	loaded, rel, err := artifact.New().LoadUploadedArchive(context.Background(), 8, artifact.UploadTargetStatic, ticket.UploadID)
	if err != nil {
		t.Fatalf("读取合并后的归档失败: %v", err)
	}
	defer artifact.New().DeleteUploadedArchive(context.Background(), rel)
	if !bytes.Equal(loaded, zipRaw) {
		t.Fatalf("落盘归档字节与原 zip 不一致: got=%d want=%d", len(loaded), len(zipRaw))
	}
}
