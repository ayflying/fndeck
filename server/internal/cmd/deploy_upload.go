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

// registerDeployUploadRoutes 注册一次性短效部署压缩包直传入口（PUT / POST 双兼容，免暴露长期 PAT）。
// 仅校验 HMAC 签名、有效期、应用归属与压缩包格式，不走全局 JWT/PAT 中间件，方便 AI 在本地终端用 curl/PowerShell 直传大目录。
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

		raw, statusCode, err := readUploadedArchiveBody(r.Request)
		if err != nil {
			r.Response.WriteHeader(statusCode)
			r.Response.WriteJson(g.Map{"code": statusCode, "message": err.Error()})
			return
		}

		receipt, err := artifactSvc.SaveUploadedArchive(r.Context(), appID, target, uploadID, raw)
		if err != nil {
			code := http.StatusBadRequest
			if gerror.Code(err) == gcode.CodeNotAuthorized {
				code = http.StatusForbidden
			}
			r.Response.WriteHeader(code)
			r.Response.WriteJson(g.Map{"code": code, "message": err.Error()})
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

// readUploadedArchiveBody 同时兼容原始二进制直传（PUT/POST --data-binary）与 multipart/form-data（curl -F file=@...）。
func readUploadedArchiveBody(req *http.Request) ([]byte, int, error) {
	limit := int64(artifact.MaxUploadArchiveBytes)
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
