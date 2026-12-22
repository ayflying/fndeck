package cmd

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"

	"github.com/ayflying/fndeck/server/internal/service/artifact"
)

// registerDeployUploadRoutes 注册一次性短效部署压缩包直传入口（支持整包直传与分片上传合并，PUT / POST 双兼容，免暴露长期 PAT）。
// 模式识别（仅从路由与 URL Query 读取，绝不调用 r.Get 避免触发 ParseForm 解析二进制体）：
//   1. 整包直传：PUT/POST /internal/deploy-uploads/:uploadId?app_id=X&target=code|static
//   2. 分片上传：PUT/POST /internal/deploy-uploads/:uploadId?app_id=X&target=code|static&part=1（分片号从 1 起，支持幂等重传）
//   3. 分片合并：POST/PUT /internal/deploy-uploads/:uploadId?app_id=X&target=code|static&complete=1&total_parts=N[&sha256=...]
func registerDeployUploadRoutes(s *ghttp.Server, artifactSvc *artifact.Service) {
	handler := func(r *ghttp.Request) {
		// 严禁调用 r.Get(...)：curl --data-binary 默认带 Content-Type: application/x-www-form-urlencoded，
		// GoFrame 的 r.Get 会触发 ParseForm 把二进制压缩包体当表单解析并因 0x3b(';') 直接 500 报错；
		// 必须仅从路由参数与 URL Query 读取元数据，保持原始二进制请求体完全不被触碰。
		uploadID := strings.TrimSpace(r.GetRouter("uploadId").String())
		query := r.Request.URL.Query()
		appID, _ := strconv.ParseInt(strings.TrimSpace(query.Get("app_id")), 10, 64)
		target := strings.TrimSpace(query.Get("target"))

		// 读体前先验签，避免非法请求消耗内存与带宽
		if _, err := artifact.VerifyUploadID(appID, target, uploadID); err != nil {
			r.Response.WriteHeader(http.StatusForbidden)
			r.Response.WriteJson(g.Map{"code": 403, "message": err.Error()})
			return
		}

		// 分支 1：分片合并完成（complete=1|true）
		if comp := strings.ToLower(strings.TrimSpace(query.Get("complete"))); comp == "1" || comp == "true" {
			totalParts, _ := strconv.Atoi(strings.TrimSpace(query.Get("total_parts")))
			expectedSHA := strings.TrimSpace(query.Get("sha256"))
			receipt, err := artifactSvc.CompleteChunkedUpload(r.Context(), appID, target, uploadID, totalParts, expectedSHA)
			if err != nil {
				writeUploadErr(r, err)
				return
			}
			r.Response.WriteHeader(http.StatusOK)
			r.Response.WriteJson(g.Map{
				"ok":          true,
				"upload_id":   receipt.UploadID,
				"target":      receipt.Target,
				"format":      receipt.Format,
				"size_bytes":  receipt.SizeBytes,
				"sha256":      receipt.SHA256,
				"total_parts": receipt.TotalParts,
			})
			return
		}

		// 分支 2：上传单个分片（part=1..N）
		if partRaw := strings.TrimSpace(query.Get("part")); partRaw != "" {
			partNum, convErr := strconv.Atoi(partRaw)
			if convErr != nil {
				r.Response.WriteHeader(http.StatusBadRequest)
				r.Response.WriteJson(g.Map{"code": 400, "message": "分片序号 part 必须为正整数"})
				return
			}
			raw, statusCode, err := readUploadedArchiveBody(r.Request, int64(artifact.MaxUploadPartBytes))
			if err != nil {
				r.Response.WriteHeader(statusCode)
				r.Response.WriteJson(g.Map{"code": statusCode, "message": err.Error()})
				return
			}
			partReceipt, err := artifactSvc.SaveUploadPart(r.Context(), appID, target, uploadID, partNum, raw)
			if err != nil {
				writeUploadErr(r, err)
				return
			}
			r.Response.WriteHeader(http.StatusOK)
			r.Response.WriteJson(g.Map{
				"ok":         true,
				"upload_id":  partReceipt.UploadID,
				"target":     partReceipt.Target,
				"part":       partReceipt.Part,
				"size_bytes": partReceipt.SizeBytes,
				"sha256":     partReceipt.SHA256,
			})
			return
		}

		// 分支 3：整包一次直传
		raw, statusCode, err := readUploadedArchiveBody(r.Request, int64(artifact.MaxUploadArchiveBytes))
		if err != nil {
			r.Response.WriteHeader(statusCode)
			r.Response.WriteJson(g.Map{"code": statusCode, "message": err.Error()})
			return
		}

		receipt, err := artifactSvc.SaveUploadedArchive(r.Context(), appID, target, uploadID, raw)
		if err != nil {
			writeUploadErr(r, err)
			return
		}

		r.Response.WriteHeader(http.StatusOK)
		r.Response.WriteJson(g.Map{
			"ok":         true,
			"upload_id":  receipt.UploadID,
			"target":     receipt.Target,
			"format":     receipt.Format,
			"size_bytes": receipt.SizeBytes,
			"sha256":     receipt.SHA256,
		})
	}

	s.BindHandler("PUT:/internal/deploy-uploads/:uploadId", handler)
	s.BindHandler("POST:/internal/deploy-uploads/:uploadId", handler)
}

func writeUploadErr(r *ghttp.Request, err error) {
	code := http.StatusBadRequest
	if gerror.Code(err) == gcode.CodeNotAuthorized {
		code = http.StatusForbidden
	}
	r.Response.WriteHeader(code)
	r.Response.WriteJson(g.Map{"code": code, "message": err.Error()})
}

// readUploadedArchiveBody 同时兼容原始二进制直传（PUT/POST --data-binary）与 multipart/form-data（curl -F file=@...）。
func readUploadedArchiveBody(req *http.Request, limit int64) ([]byte, int, error) {
	if limit <= 0 {
		limit = int64(artifact.MaxUploadArchiveBytes)
	}
	ct := strings.ToLower(strings.TrimSpace(req.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := req.ParseMultipartForm(16 << 20); err != nil {
			return nil, http.StatusBadRequest, gerror.Wrap(err, "解析 multipart 上传请求失败")
		}
		defer func() {
			if req.MultipartForm != nil {
				_ = req.MultipartForm.RemoveAll()
			}
		}()
		var fileHeaderKey string
		if req.MultipartForm != nil {
			for k, files := range req.MultipartForm.File {
				if len(files) > 0 {
					fileHeaderKey = k
					break
				}
			}
		}
		if fileHeaderKey == "" {
			return nil, http.StatusBadRequest, gerror.New("multipart 表单中未找到上传压缩包文件字段")
		}
		f, _, err := req.FormFile(fileHeaderKey)
		if err != nil {
			return nil, http.StatusBadRequest, gerror.Wrap(err, "读取上传文件字段失败")
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, limit+1))
		if err != nil {
			return nil, http.StatusBadRequest, gerror.Wrap(err, "读取上传压缩包内容失败")
		}
		if int64(len(raw)) > limit {
			return nil, http.StatusRequestEntityTooLarge, gerror.Newf("上传压缩包超过上限（最大 %d MB）", limit/(1024*1024))
		}
		return raw, http.StatusOK, nil
	}

	raw, err := io.ReadAll(io.LimitReader(req.Body, limit+1))
	if err != nil {
		return nil, http.StatusBadRequest, gerror.Wrap(err, "读取请求体失败")
	}
	if int64(len(raw)) > limit {
		return nil, http.StatusRequestEntityTooLarge, gerror.Newf("上传压缩包超过上限（最大 %d MB）", limit/(1024*1024))
	}
	return raw, http.StatusOK, nil
}
