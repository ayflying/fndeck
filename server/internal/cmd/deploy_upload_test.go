package cmd

import (
	"archive/zip"
	"bytes"
	"context"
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
	gotRaw, code, err := readUploadedArchiveBody(reqRaw)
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
	gotMP, codeMP, errMP := readUploadedArchiveBody(reqMP)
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
