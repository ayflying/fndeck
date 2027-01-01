package cmd

import (
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"

	"github.com/ayflying/fndeck/server/internal/service/appdata"
	"github.com/ayflying/fndeck/server/internal/service/appstorage"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	svcMiddleware "github.com/ayflying/fndeck/server/internal/service/middleware"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
)

// registerFileRoutes 注册应用云存储的公开/签名直链入口以及面向运行期代码的 /data/v1/files 接口。
func registerFileRoutes(s *ghttp.Server, middlewareSvc *svcMiddleware.Service) {
	storageSvc := appstorage.New()
	artifactSvc := artifact.New()

	// 1. 公开与短期签名直链下载入口：GET /files/{app_id}/{path...}
	s.BindHandler("GET:/files/:app_id/*file_path", func(r *ghttp.Request) {
		ctx := r.Context()
		appID, err := strconv.ParseInt(strings.TrimSpace(r.Get("app_id").String()), 10, 64)
		if err != nil || appID <= 0 {
			r.Response.WriteHeader(http.StatusBadRequest)
			r.Response.WriteJson(g.Map{"code": 400, "message": "无效的应用 ID"})
			return
		}
		rawPath := strings.TrimLeft(r.Get("file_path").String(), "/")
		if decoded, uErr := url.PathUnescape(rawPath); uErr == nil {
			rawPath = decoded
		}
		meta, err := storageSvc.GetFileMeta(ctx, appID, rawPath)
		if err != nil {
			r.Response.WriteHeader(http.StatusNotFound)
			r.Response.WriteJson(g.Map{"code": 404, "message": "文件不存在"})
			return
		}
		// 非公开文件必须携带有效的短期 HMAC 签名
		if !meta.IsPublic {
			exp, _ := strconv.ParseInt(strings.TrimSpace(r.Get("expires").String()), 10, 64)
			sig := strings.TrimSpace(r.Get("sig").String())
			if !appstorage.VerifyFileSignature(appID, meta.FilePath, exp, sig) {
				r.Response.WriteHeader(http.StatusForbidden)
				r.Response.WriteJson(g.Map{"code": 403, "message": "私有文件缺少有效签名或链接已过期"})
				return
			}
		}

		// 校验按量计费欠费与云存储下载次数/出网流量上限
		meter := billing.DefaultMeter()
		ownerMeta, _ := meter.ResolveAppOwnerMeta(ctx, appID)
		if ownerMeta != nil {
			if reason := meter.CheckAllowed(ctx, ownerMeta.OwnerUserID, appID, billing.CheckKindStorageDownload); reason != nil {
				r.Response.WriteHeader(reason.HTTPStatus)
				r.Response.WriteJson(g.Map{"code": reason.HTTPStatus, "message": reason.Message})
				return
			}
		}

		startedAt := time.Now()
		_, stream, err := storageSvc.OpenFileStream(ctx, appID, meta.FilePath, r.Header.Get("Range"))
		if err != nil {
			r.Response.WriteHeader(http.StatusNotFound)
			r.Response.WriteJson(g.Map{"code": 404, "message": "读取文件内容失败"})
			return
		}
		defer stream.Body.Close()

		rawW := r.Response.RawWriter()
		hdr := rawW.Header()
		applySafeFileDownloadHeaders(hdr, meta.FilePath, meta.ContentType)
		if len(meta.Sha256) >= 16 {
			hdr.Set("ETag", `"`+meta.Sha256[:16]+`"`)
		}
		if meta.IsPublic {
			hdr.Set("Cache-Control", "private, max-age=300")
		} else {
			hdr.Set("Cache-Control", "private, no-store")
		}
		if stream.AcceptRanges != "" {
			hdr.Set("Accept-Ranges", stream.AcceptRanges)
		} else {
			hdr.Set("Accept-Ranges", "bytes")
		}
		if stream.ContentRange != "" {
			hdr.Set("Content-Range", stream.ContentRange)
		}
		if stream.ContentLength >= 0 {
			hdr.Set("Content-Length", strconv.FormatInt(stream.ContentLength, 10))
		}
		statusCode := stream.StatusCode
		if statusCode <= 0 {
			statusCode = http.StatusOK
		}
		rawW.WriteHeader(statusCode)
		written, _ := io.Copy(rawW, stream.Body)

		if ownerMeta != nil {
			meter.RecordStorageDownload(ctx, appID, 1, written)
			telemetry.Default().RecordUsageEvent(telemetry.UsageEventRecord{
				UserID:      ownerMeta.OwnerUserID,
				WorkspaceID: ownerMeta.WorkspaceID,
				AppID:       appID,
				Workspace:   ownerMeta.WorkspaceSlug,
				App:         ownerMeta.AppSlug,
				Category:    telemetry.CategoryStorage,
				Operation:   "storage_download",
				Target:      meta.FilePath,
				Method:      r.Method,
				Path:        r.URL.Path,
				Status:      statusCode,
				LatencyMs:   float64(time.Since(startedAt).Microseconds()) / 1000.0,
				EgressBytes: written,
			})
		}
	})

	// 2. 运行期数据文件接口：/data/v1/files（复用 FNDECK_DATA_TOKEN 认证与 RU/WU 计费中间件）
	s.Group("/data/v1/files", func(group *ghttp.RouterGroup) {
		group.Middleware(middlewareSvc.AppDataAuth)

		// 列举文件：GET /data/v1/files?prefix=&limit=200
		group.GET("/", func(r *ghttp.Request) {
			appID, err := appdata.MustDataAppID(r.Context())
			if err != nil {
				r.Response.WriteHeader(http.StatusUnauthorized)
				r.Response.WriteJson(g.Map{"code": 401, "message": err.Error()})
				return
			}
			prefix := r.Get("prefix").String()
			limit := r.Get("limit", 200).Int()
			res, err := storageSvc.ListFiles(r.Context(), appID, prefix, limit)
			if err != nil {
				r.Response.WriteHeader(http.StatusBadRequest)
				r.Response.WriteJson(g.Map{"code": 400, "message": err.Error()})
				return
			}
			r.Response.WriteJson(g.Map{"code": 0, "message": "", "data": res})
		})

		// 上传/覆盖原始文件：PUT /data/v1/files?path=images/a.png&public=false
		group.PUT("/", func(r *ghttp.Request) {
			appID, err := appdata.MustDataAppID(r.Context())
			if err != nil {
				r.Response.WriteHeader(http.StatusUnauthorized)
				r.Response.WriteJson(g.Map{"code": 401, "message": err.Error()})
				return
			}
			q := r.Request.URL.Query()
			filePath := strings.TrimSpace(q.Get("path"))
			pubRaw := strings.ToLower(strings.TrimSpace(q.Get("public")))
			isPublic := pubRaw == "1" || pubRaw == "true" || pubRaw == "yes" || pubRaw == "on"
			ct := strings.TrimSpace(r.Header.Get("Content-Type"))
			if strings.HasPrefix(strings.ToLower(ct), "application/octet-stream") {
				ct = ""
			}
			startedAt := time.Now()
			eq := resolveEffectiveFileUploadQuota(r.Context(), appID, "chunked")
			if statusCode, quotaErr := validateRequestedUploadSize(0, eq); quotaErr != nil {
				r.Response.WriteHeader(statusCode)
				r.Response.WriteJson(g.Map{"code": statusCode, "message": quotaErr.Error()})
				return
			}
			body, statusCode, readErr := readFileUploadBody(r.Request, eq.MaxDirectPutBytes, eq.StorageQuota.Limited && eq.MaxDirectPutBytes == eq.StorageQuota.RemainingBytes)
			if readErr != nil {
				r.Response.WriteHeader(statusCode)
				r.Response.WriteJson(g.Map{"code": statusCode, "message": readErr.Error()})
				return
			}
			meter := billing.DefaultMeter()
			ownerMeta, _ := meter.ResolveAppOwnerMeta(r.Context(), appID)
			if ownerMeta != nil {
				if reason := meter.CheckCapacityIncoming(r.Context(), ownerMeta.OwnerUserID, appID, billing.CheckKindStorageUpload, int64(len(body))); reason != nil {
					r.Response.WriteHeader(reason.HTTPStatus)
					r.Response.WriteJson(g.Map{"code": reason.HTTPStatus, "message": reason.Message})
					return
				}
			}
			item, err := storageSvc.PutFile(r.Context(), appID, filePath, body, ct, isPublic)
			if err != nil {
				r.Response.WriteHeader(http.StatusBadRequest)
				r.Response.WriteJson(g.Map{"code": 400, "message": err.Error()})
				return
			}
			meter.RecordStorageUpload(r.Context(), appID, 1)
			if ownerMeta != nil {
				telemetry.Default().RecordUsageEvent(telemetry.UsageEventRecord{
					UserID:      ownerMeta.OwnerUserID,
					WorkspaceID: ownerMeta.WorkspaceID,
					AppID:       appID,
					Workspace:   ownerMeta.WorkspaceSlug,
					App:         ownerMeta.AppSlug,
					Category:    telemetry.CategoryStorage,
					Operation:   "storage_upload",
					Target:      item.FilePath,
					Method:      r.Method,
					Path:        r.URL.Path,
					Status:      http.StatusOK,
					LatencyMs:   float64(time.Since(startedAt).Microseconds()) / 1000.0,
				})
			}
			r.Response.WriteJson(g.Map{"code": 0, "message": "", "data": g.Map{"file": item}})
		})

		// 下载文件二进制流：GET /data/v1/files/download?path=images/a.png
		group.GET("/download", func(r *ghttp.Request) {
			appID, err := appdata.MustDataAppID(r.Context())
			if err != nil {
				r.Response.WriteHeader(http.StatusUnauthorized)
				r.Response.WriteJson(g.Map{"code": 401, "message": err.Error()})
				return
			}
			startedAt := time.Now()
			meter := billing.DefaultMeter()
			ownerMeta, _ := meter.ResolveAppOwnerMeta(r.Context(), appID)
			if ownerMeta != nil {
				if reason := meter.CheckAllowed(r.Context(), ownerMeta.OwnerUserID, appID, billing.CheckKindStorageDownload); reason != nil {
					r.Response.WriteHeader(reason.HTTPStatus)
					r.Response.WriteJson(g.Map{"code": reason.HTTPStatus, "message": reason.Message})
					return
				}
			}
			meta, stream, err := storageSvc.OpenFileStream(r.Context(), appID, r.Get("path").String(), r.Header.Get("Range"))
			if err != nil {
				r.Response.WriteHeader(http.StatusNotFound)
				r.Response.WriteJson(g.Map{"code": 404, "message": err.Error()})
				return
			}
			defer stream.Body.Close()

			rawW := r.Response.RawWriter()
			hdr := rawW.Header()
			hdr.Set("Content-Type", meta.ContentType)
			hdr.Set("X-Content-Type-Options", "nosniff")
			if stream.AcceptRanges != "" {
				hdr.Set("Accept-Ranges", stream.AcceptRanges)
			} else {
				hdr.Set("Accept-Ranges", "bytes")
			}
			if stream.ContentRange != "" {
				hdr.Set("Content-Range", stream.ContentRange)
			}
			if stream.ContentLength >= 0 {
				hdr.Set("Content-Length", strconv.FormatInt(stream.ContentLength, 10))
			}
			statusCode := stream.StatusCode
			if statusCode <= 0 {
				statusCode = http.StatusOK
			}
			rawW.WriteHeader(statusCode)
			written, _ := io.Copy(rawW, stream.Body)
			meter.RecordStorageDownload(r.Context(), appID, 1, written)
			if ownerMeta != nil {
				telemetry.Default().RecordUsageEvent(telemetry.UsageEventRecord{
					UserID:      ownerMeta.OwnerUserID,
					WorkspaceID: ownerMeta.WorkspaceID,
					AppID:       appID,
					Workspace:   ownerMeta.WorkspaceSlug,
					App:         ownerMeta.AppSlug,
					Category:    telemetry.CategoryStorage,
					Operation:   "storage_download",
					Target:      meta.FilePath,
					Method:      r.Method,
					Path:        r.URL.Path,
					Status:      statusCode,
					LatencyMs:   float64(time.Since(startedAt).Microseconds()) / 1000.0,
					EgressBytes: written,
				})
			}
		})

		// 为私有文件签发短期下载链接：POST /data/v1/files/sign
		group.POST("/sign", func(r *ghttp.Request) {
			appID, err := appdata.MustDataAppID(r.Context())
			if err != nil {
				r.Response.WriteHeader(http.StatusUnauthorized)
				r.Response.WriteJson(g.Map{"code": 401, "message": err.Error()})
				return
			}
			var body struct {
				Path       string `json:"path"`
				TTLSeconds int    `json:"ttl_seconds"`
			}
			_ = r.Parse(&body)
			meta, err := storageSvc.GetFileMeta(r.Context(), appID, body.Path)
			if err != nil {
				r.Response.WriteHeader(http.StatusNotFound)
				r.Response.WriteJson(g.Map{"code": 404, "message": err.Error()})
				return
			}
			signedURL, exp := storageSvc.SignFilePath(appID, meta.FilePath, body.TTLSeconds)
			r.Response.WriteJson(g.Map{
				"code":    0,
				"message": "",
				"data": g.Map{
					"signed_url":   signedURL,
					"expires_unix": exp,
				},
			})
		})

		// 删除文件：DELETE /data/v1/files?path=images/a.png
		group.DELETE("/", func(r *ghttp.Request) {
			appID, err := appdata.MustDataAppID(r.Context())
			if err != nil {
				r.Response.WriteHeader(http.StatusUnauthorized)
				r.Response.WriteJson(g.Map{"code": 401, "message": err.Error()})
				return
			}
			if err := storageSvc.DeleteFile(r.Context(), appID, r.Get("path").String()); err != nil {
				r.Response.WriteHeader(http.StatusNotFound)
				r.Response.WriteJson(g.Map{"code": 404, "message": err.Error()})
				return
			}
			r.Response.WriteJson(g.Map{"code": 0, "message": "", "data": g.Map{"deleted": true}})
		})

		// 注册仿 S3 风格分片上传与客户端预签名直传路由
		registerFileUploadRoutes(s, group, storageSvc, artifactSvc)
	})
}

// applySafeFileDownloadHeaders 为挂载在平台主域的 /files/:app_id/* 响应施加同源隔离与防 XSS 安全头：
// 1. 始终下发 nosniff、X-Frame-Options: DENY 与 CSP sandbox，阻断在平台主域执行脚本窃取控制台令牌；
// 2. 对 HTML / SVG / XML / JS 等可执行脚本类型强制以附件形式下载，普通图片与音视频仍可正常内联展示。
func applySafeFileDownloadHeaders(h http.Header, filePath, contentType string) {
	if h == nil {
		return
	}
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		ct = "application/octet-stream"
	}
	h.Set("Content-Type", ct)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")

	if isActiveScriptableFile(filePath, ct) {
		baseName := filepath.Base(strings.ReplaceAll(filePath, "\\", "/"))
		baseName = strings.NewReplacer(`"`, "_", "\r", "", "\n", "").Replace(baseName)
		if baseName == "" || baseName == "." || baseName == "/" {
			baseName = "download"
		}
		h.Set("Content-Disposition", `attachment; filename="`+baseName+`"`)
	}
}

func isActiveScriptableFile(filePath, contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType = strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	} else {
		mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	}
	switch mediaType {
	case "text/html", "application/xhtml+xml", "image/svg+xml",
		"text/xml", "application/xml", "text/xsl", "application/xslt+xml",
		"text/javascript", "application/javascript", "application/x-javascript",
		"application/ecmascript", "text/ecmascript", "application/x-shockwave-flash":
		return true
	}
	switch strings.ToLower(filepath.Ext(filePath)) {
	case ".html", ".htm", ".xhtml", ".shtml", ".svg", ".svgz", ".xml", ".xsl", ".xslt", ".js", ".mjs", ".cjs", ".swf":
		return true
	}
	return false
}
