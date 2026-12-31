package cmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"

	"github.com/ayflying/fndeck/server/internal/service/appdata"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
)

func TestApplySafeFileDownloadHeaders(t *testing.T) {
	// 1. HTML / SVG 必须带 nosniff、sandbox CSP 与 attachment 附件下载头，防止在平台主域执行同源脚本
	for _, tc := range []struct {
		path string
		ct   string
	}{
		{"poc.html", "text/html; charset=utf-8"},
		{"icon.svg", "image/svg+xml"},
		{"app.js", "application/javascript"},
		{"evil.htm", "text/plain"},
	} {
		h := make(http.Header)
		applySafeFileDownloadHeaders(h, tc.path, tc.ct)
		if h.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s 缺少 nosniff 头", tc.path)
		}
		if !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
			t.Fatalf("%s 缺少 CSP sandbox 头: %q", tc.path, h.Get("Content-Security-Policy"))
		}
		if !strings.HasPrefix(h.Get("Content-Disposition"), "attachment;") {
			t.Fatalf("%s 必须强制 attachment 下载，实际=%q", tc.path, h.Get("Content-Disposition"))
		}
	}

	// 2. 普通图片保留内联展示但仍附带 nosniff 与 sandbox CSP
	hImg := make(http.Header)
	applySafeFileDownloadHeaders(hImg, "images/banner.png", "image/png")
	if hImg.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("图片响应缺少 nosniff 头")
	}
	if hImg.Get("Content-Disposition") != "" {
		t.Fatalf("普通 PNG 图片不应强制附件下载，实际=%q", hImg.Get("Content-Disposition"))
	}
}

func TestDataFilesMultipartUploadFlow(t *testing.T) {
	t.Setenv("FNDECK_JWT_SECRET", "file-routes-multipart-secret")
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())

	s := g.Server(fmt.Sprintf("test-file-multipart-%d", time.Now().UnixNano()))
	s.SetAccessLogEnabled(false)
	s.SetErrorLogEnabled(false)
	s.SetDumpRouterMap(false)
	s.SetPort(0)

	artifactSvc := artifact.New()
	s.Group("/data/v1/files", func(group *ghttp.RouterGroup) {
		group.Middleware(func(r *ghttp.Request) {
			r.SetCtx(appdata.WithDataAppID(r.Context(), 77))
			r.Middleware.Next()
		})
		group.POST("/multipart", handleDataFileMultipartInit)
		group.PUT("/multipart", func(r *ghttp.Request) {
			handleDataFileMultipartPart(r, artifactSvc)
		})
	})

	if err := s.Start(); err != nil {
		t.Fatalf("启动测试 HTTP 服务失败: %v", err)
	}
	defer func() { _ = s.Shutdown() }()

	base := fmt.Sprintf("http://127.0.0.1:%d/data/v1/files", s.GetListenedPort())
	resp, err := http.Post(base+"/multipart", "application/json", nil)
	if err != nil {
		t.Fatalf("申请 multipart upload_id 失败: %v", err)
	}
	defer resp.Body.Close()
	var initBody struct {
		Code int `json:"code"`
		Data struct {
			UploadID string `json:"upload_id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&initBody); err != nil || initBody.Data.UploadID == "" {
		t.Fatalf("解析 multipart upload_id 响应失败: err=%v body=%+v", err, initBody)
	}

	// 包含 0x3b(';') 的原始二进制块，验证不触发 ParseForm 报错
	part1 := []byte("bin;part1;\x00\xff")
	part2 := []byte("bin;part2;\x01\xfe")
	for idx, chunk := range [][]byte{part1, part2} {
		req, _ := http.NewRequest(http.MethodPut, fmt.Sprintf("%s/multipart?upload_id=%s&part=%d", base, initBody.Data.UploadID, idx+1), bytes.NewReader(chunk))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		pResp, pErr := http.DefaultClient.Do(req)
		if pErr != nil || pResp.StatusCode != http.StatusOK {
			t.Fatalf("上传分片 %d 失败: err=%v resp=%v", idx+1, pErr, pResp)
		}
		_ = pResp.Body.Close()
	}

	full := append(append([]byte{}, part1...), part2...)
	sum := sha256.Sum256(full)
	receipt, err := artifactSvc.CompleteChunkedUpload(context.Background(), 77, artifact.UploadTargetFile, initBody.Data.UploadID, 2, hex.EncodeToString(sum[:]))
	if err != nil || receipt.SizeBytes != int64(len(full)) {
		t.Fatalf("合并云存储分片失败: err=%v receipt=%+v", err, receipt)
	}
	loaded, rel, err := artifactSvc.LoadUploadedArchive(context.Background(), 77, artifact.UploadTargetFile, initBody.Data.UploadID)
	if err != nil || !bytes.Equal(loaded, full) {
		t.Fatalf("回读合并后云存储文件不匹配: err=%v", err)
	}
	artifactSvc.DeleteUploadedArchive(context.Background(), rel)
}
