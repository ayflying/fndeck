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
	"github.com/ayflying/fndeck/server/internal/service/appstorage"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/billing"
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
	t.Setenv("FNDECK_MASTER_KEY", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())
	artifact.ResetDefaultStore()
	defer artifact.ResetDefaultStore()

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
		group.DELETE("/multipart", func(r *ghttp.Request) {
			handleDataFileMultipartAbort(r, artifactSvc)
		})
		group.POST("/presign", handleDataFilePresign)
	})
	s.BindHandler("OPTIONS:/files/uploads/:token", func(r *ghttp.Request) {
		handlePresignedFileUpload(r, nil, artifactSvc)
	})
	s.BindHandler("PUT:/files/uploads/:token", func(r *ghttp.Request) {
		handlePresignedFileUpload(r, nil, artifactSvc)
	})
	s.BindHandler("DELETE:/files/uploads/:token", func(r *ghttp.Request) {
		handlePresignedFileUpload(r, nil, artifactSvc)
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
			Mode     string `json:"mode"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&initBody); err != nil || initBody.Data.UploadID == "" {
		t.Fatalf("解析 multipart upload_id 响应失败: err=%v body=%+v", err, initBody)
	}

	// 包含 0x3b(';') 的原始二进制块，验证不触发 ParseForm 报错且兼容 S3 partNumber 别名与 ETag 响应头
	part1 := []byte("bin;part1;\x00\xff")
	part2 := []byte("bin;part2;\x01\xfe")
	for idx, chunk := range [][]byte{part1, part2} {
		param := "part"
		if idx == 1 {
			param = "partNumber"
		}
		req, _ := http.NewRequest(http.MethodPut, fmt.Sprintf("%s/multipart?upload_id=%s&%s=%d", base, initBody.Data.UploadID, param, idx+1), bytes.NewReader(chunk))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		pResp, pErr := http.DefaultClient.Do(req)
		if pErr != nil || pResp.StatusCode != http.StatusOK {
			t.Fatalf("上传分片 %d 失败: err=%v resp=%v", idx+1, pErr, pResp)
		}
		if pResp.Header.Get("ETag") == "" {
			t.Fatalf("分片 %d 响应缺少 ETag 头", idx+1)
		}
		_ = pResp.Body.Close()
	}

	// 直接流式合并至最终业务路径（不经 tmp-uploads 二次搬运）
	full := append(append([]byte{}, part1...), part2...)
	sum := sha256.Sum256(full)
	sz, sumHex, err := artifactSvc.AssembleFileUploadDirect(context.Background(), 77, initBody.Data.UploadID, 2, hex.EncodeToString(sum[:]), "files/app_77/demo.bin", 10<<20)
	if err != nil || sz != int64(len(full)) || sumHex != hex.EncodeToString(sum[:]) {
		t.Fatalf("本地流式直写云存储分片失败: sz=%d sha=%q err=%v", sz, sumHex, err)
	}
	loaded, err := artifact.DefaultStore().Get(context.Background(), "files/app_77/demo.bin")
	if err != nil || !bytes.Equal(loaded, full) {
		t.Fatalf("回读直写后的云存储文件不匹配: err=%v", err)
	}

	// 预签名直传：签发链接 -> 校验 CORS OPTIONS -> 浏览器免令牌分片直传 -> DELETE 取消
	pReqBody := bytes.NewBufferString(`{"path":"uploads/browser.bin","public":true}`)
	presignResp, err := http.Post(base+"/presign", "application/json", pReqBody)
	if err != nil {
		t.Fatalf("签发 presign 链接失败: %v", err)
	}
	defer presignResp.Body.Close()
	var presignBody struct {
		Code int `json:"code"`
		Data struct {
			UploadURL string `json:"upload_url"`
		} `json:"data"`
	}
	if err := json.NewDecoder(presignResp.Body).Decode(&presignBody); err != nil || !strings.Contains(presignBody.Data.UploadURL, "/files/uploads/fup_") {
		t.Fatalf("解析 presign 响应失败: err=%v body=%+v", err, presignBody)
	}
	optReq, _ := http.NewRequest(http.MethodOptions, presignBody.Data.UploadURL, nil)
	optResp, err := http.DefaultClient.Do(optReq)
	if err != nil || optResp.StatusCode != http.StatusNoContent || optResp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("预签名直传 CORS 预检失败: err=%v resp=%v", err, optResp)
	}
	_ = optResp.Body.Close()

	putReq, _ := http.NewRequest(http.MethodPut, presignBody.Data.UploadURL+"?part=1", bytes.NewReader([]byte("direct-browser-chunk")))
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil || putResp.StatusCode != http.StatusOK || putResp.Header.Get("ETag") == "" {
		t.Fatalf("预签名直传分片失败: err=%v resp=%v", err, putResp)
	}
	_ = putResp.Body.Close()

	delReq, _ := http.NewRequest(http.MethodDelete, presignBody.Data.UploadURL, nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusOK {
		t.Fatalf("预签名取消上传失败: err=%v resp=%v", err, delResp)
	}
	_ = delResp.Body.Close()
}

func TestResolveHubPublicURLPrefersPublicDomainOverPrivateIP(t *testing.T) {
	t.Setenv("FNDECK_PUBLIC_URL", "")
	t.Setenv("FNDECK_HUB_PUBLIC_URL", "http://10.7.122.184:18000")
	t.Setenv("FNDECK_BASE_DOMAIN", "fn.yunloli.cn")
	t.Setenv("FNDECK_PUBLIC_SCHEME", "https")

	// 1. 系统配置了公网域名 fn.yunloli.cn 时，即使编排环境变量和请求 Host 为内网 IP，也必须返回 https://fn.yunloli.cn
	req, _ := http.NewRequest(http.MethodPost, "http://10.7.122.184:18000/data/v1/files/presign", nil)
	req.Host = "10.7.122.184:18000"
	if got := resolveHubPublicURL(req); got != "https://fn.yunloli.cn" {
		t.Fatalf("期望优先返回公网域名 https://fn.yunloli.cn，实际=%q", got)
	}

	// 2. 显式配置了公网 FNDECK_PUBLIC_URL 时优先采用
	t.Setenv("FNDECK_PUBLIC_URL", "https://hub.example.com/")
	if got := resolveHubPublicURL(req); got != "https://hub.example.com" {
		t.Fatalf("期望返回显式公网 FNDECK_PUBLIC_URL，实际=%q", got)
	}

	// 3. 纯内网部署（无公网域名）时兜底回退私网环境变量
	t.Setenv("FNDECK_PUBLIC_URL", "")
	t.Setenv("FNDECK_BASE_DOMAIN", "fn.local.test")
	if got := resolveHubPublicURL(req); got != "http://10.7.122.184:18000" {
		t.Fatalf("纯内网环境应兜底返回内网地址，实际=%q", got)
	}
}

func TestFileUploadMaxLimit2GBAndQuotaClamp(t *testing.T) {
	const twoGB int64 = 2 * 1024 * 1024 * 1024
	if appstorage.MaxMultipartFileBytes != twoGB {
		t.Fatalf("期望单文件分片硬上限为 2GB (%d)，实际=%d", twoGB, appstorage.MaxMultipartFileBytes)
	}

	// 1. 不受套餐限制时保留 2GB 上限
	unlim := billing.AppCloudStorageQuota{Limited: false, RemainingBytes: -1}
	if got := billing.ClampUploadLimitByQuota(twoGB, unlim); got != twoGB {
		t.Fatalf("不限套餐应返回 2GB，实际=%d", got)
	}

	// 2. 套餐剩余空间大于 2GB 时仍受单文件 2GB 约束
	largeRem := billing.AppCloudStorageQuota{Limited: true, PlanName: "专业版", QuotaBytes: 10 << 30, UsedBytes: 1 << 30, RemainingBytes: 9 << 30}
	if got := billing.ClampUploadLimitByQuota(twoGB, largeRem); got != twoGB {
		t.Fatalf("剩余空间 > 2GB 应封顶 2GB，实际=%d", got)
	}

	// 3. 套餐剩余空间小于 2GB 时直接收敛为剩余空间
	smallRem := billing.AppCloudStorageQuota{Limited: true, PlanName: "免费版", QuotaBytes: 500 << 20, UsedBytes: 420 << 20, RemainingBytes: 80 << 20}
	if got := billing.ClampUploadLimitByQuota(twoGB, smallRem); got != 80<<20 {
		t.Fatalf("剩余空间 80MB 应收敛为 80MB，实际=%d", got)
	}
	if got := billing.ClampUploadLimitByQuota(int64(appstorage.MaxSingleFileBytes), smallRem); got != 80<<20 {
		t.Fatalf("单次直传上限也应收敛为剩余空间 80MB，实际=%d", got)
	}

	// 4. 申报文件大小超过剩余空间返回 429，超过 2GB 平台上限返回 413
	eqSmall := effectiveFileUploadQuota{
		BaseMaxTotalBytes: twoGB,
		MaxTotalBytes:     80 << 20,
		MaxDirectPutBytes: 80 << 20,
		MaxPartBytes:      int64(artifact.MaxUploadPartBytes),
		StorageQuota:      smallRem,
	}
	if code, err := validateRequestedUploadSize(90<<20, eqSmall); err == nil || code != http.StatusTooManyRequests {
		t.Fatalf("超过套餐剩余空间应返回 429，实际 code=%d err=%v", code, err)
	}
	eqUnlim := effectiveFileUploadQuota{
		BaseMaxTotalBytes: twoGB,
		MaxTotalBytes:     twoGB,
		MaxDirectPutBytes: int64(appstorage.MaxSingleFileBytes),
		MaxPartBytes:      int64(artifact.MaxUploadPartBytes),
		StorageQuota:      unlim,
	}
	if code, err := validateRequestedUploadSize(twoGB+1, eqUnlim); err == nil || code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超过 2GB 平台硬上限应返回 413，实际 code=%d err=%v", code, err)
	}

	// 5. 剩余空间为 0 时直接拒绝初始化上传（429）
	exhausted := effectiveFileUploadQuota{
		BaseMaxTotalBytes: twoGB,
		MaxTotalBytes:     0,
		StorageQuota:      billing.AppCloudStorageQuota{Limited: true, PlanName: "免费版", QuotaBytes: 100 << 20, UsedBytes: 100 << 20, RemainingBytes: 0},
	}
	if code, err := validateRequestedUploadSize(0, exhausted); err == nil || code != http.StatusTooManyRequests {
		t.Fatalf("剩余空间为 0 时应直接返回 429，实际 code=%d err=%v", code, err)
	}
}
