package cmd

import (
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
		_, data, err := storageSvc.GetFile(ctx, appID, meta.FilePath)
		if err != nil {
			r.Response.WriteHeader(http.StatusNotFound)
			r.Response.WriteJson(g.Map{"code": 404, "message": "读取文件内容失败"})
			return
		}
		applySafeFileDownloadHeaders(r.Response.Header(), meta.FilePath, meta.ContentType)
		if meta.Sha256 != "" {
			r.Response.Header().Set("ETag", `"`+meta.Sha256[:16]+`"`)
		}
		if meta.IsPublic {
			r.Response.Header().Set("Cache-Control", "private, max-age=300")
		} else {
			r.Response.Header().Set("Cache-Control", "private, no-store")
		}
		r.Response.WriteHeader(http.StatusOK)
		r.Response.Write(data)

		if ownerMeta != nil {
			meter.RecordStorageDownload(ctx, appID, 1, int64(len(data)))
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
				Status:      http.StatusOK,
				LatencyMs:   float64(time.Since(startedAt).Microseconds()) / 1000.0,
				EgressBytes: int64(len(data)),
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
			filePath := strings.TrimSpace(r.Get("path").String())
			isPublic := r.Get("public").Bool()
			ct := strings.TrimSpace(r.Header.Get("Content-Type"))
			if strings.HasPrefix(strings.ToLower(ct), "application/octet-stream") {
				ct = ""
			}
			startedAt := time.Now()
			body := r.GetBody()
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
			meta, data, err := storageSvc.GetFile(r.Context(), appID, r.Get("path").String())
			if err != nil {
				r.Response.WriteHeader(http.StatusNotFound)
				r.Response.WriteJson(g.Map{"code": 404, "message": err.Error()})
				return
			}
			r.Response.Header().Set("Content-Type", meta.ContentType)
			r.Response.Header().Set("X-Content-Type-Options", "nosniff")
			r.Response.WriteHeader(http.StatusOK)
			r.Response.Write(data)
			meter.RecordStorageDownload(r.Context(), appID, 1, int64(len(data)))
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
					Status:      http.StatusOK,
					LatencyMs:   float64(time.Since(startedAt).Microseconds()) / 1000.0,
					EgressBytes: int64(len(data)),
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

		// 大文件分片上传 Step 1：签发短效 upload_id（POST /data/v1/files/multipart）
		group.POST("/multipart", handleDataFileMultipartInit)

		// 大文件分片上传 Step 2：逐片上传二进制流（PUT /data/v1/files/multipart?upload_id=<id>&part=<1..N>）
		// 仅从 URL Query 读取元数据，避免 GoFrame ParseForm 触碰原始二进制请求体。
		group.PUT("/multipart", func(r *ghttp.Request) {
			handleDataFileMultipartPart(r, artifactSvc)
		})

		// 大文件分片上传 Step 3：服务端校验合并并落盘至应用云存储（POST /data/v1/files/multipart/complete）
		group.POST("/multipart/complete", func(r *ghttp.Request) {
			handleDataFileMultipartComplete(r, storageSvc, artifactSvc)
		})
	})
}

func handleDataFileMultipartInit(r *ghttp.Request) {
	appID, err := appdata.MustDataAppID(r.Context())
	if err != nil {
		r.Response.WriteHeader(http.StatusUnauthorized)
		r.Response.WriteJson(g.Map{"code": 401, "message": err.Error()})
		return
	}
	ticket, err := artifact.IssueUploadTicket(appID, artifact.UploadTargetFile, artifact.DefaultUploadTTL)
	if err != nil {
		r.Response.WriteHeader(http.StatusInternalServerError)
		r.Response.WriteJson(g.Map{"code": 500, "message": err.Error()})
		return
	}
	r.Response.WriteJson(g.Map{
		"code":    0,
		"message": "",
		"data": g.Map{
			"upload_id":               ticket.UploadID,
			"recommended_chunk_bytes": artifact.RecommendedUploadChunkBytes,
			"max_part_bytes":          artifact.MaxUploadPartBytes,
			"max_parts":               artifact.MaxUploadParts,
			"max_total_bytes":         appstorage.MaxSingleFileBytes,
			"expires_at":              ticket.ExpiresAt.Format(time.RFC3339),
		},
	})
}

func handleDataFileMultipartPart(r *ghttp.Request, artifactSvc *artifact.Service) {
	appID, err := appdata.MustDataAppID(r.Context())
	if err != nil {
		r.Response.WriteHeader(http.StatusUnauthorized)
		r.Response.WriteJson(g.Map{"code": 401, "message": err.Error()})
		return
	}
	q := r.Request.URL.Query()
	uploadID := strings.TrimSpace(q.Get("upload_id"))
	partNum, convErr := strconv.Atoi(strings.TrimSpace(q.Get("part")))
	if uploadID == "" || convErr != nil || partNum < 1 {
		r.Response.WriteHeader(http.StatusBadRequest)
		r.Response.WriteJson(g.Map{"code": 400, "message": "请提供有效的 upload_id 与正整数分片序号 part"})
		return
	}
	raw, statusCode, readErr := readUploadedArchiveBody(r.Request, int64(artifact.MaxUploadPartBytes))
	if readErr != nil {
		r.Response.WriteHeader(statusCode)
		r.Response.WriteJson(g.Map{"code": statusCode, "message": readErr.Error()})
		return
	}
	receipt, err := artifactSvc.SaveUploadPart(r.Context(), appID, artifact.UploadTargetFile, uploadID, partNum, raw)
	if err != nil {
		writeUploadErr(r, err)
		return
	}
	r.Response.WriteJson(g.Map{"code": 0, "message": "", "data": receipt})
}

func handleDataFileMultipartComplete(r *ghttp.Request, storageSvc *appstorage.Service, artifactSvc *artifact.Service) {
	appID, err := appdata.MustDataAppID(r.Context())
	if err != nil {
		r.Response.WriteHeader(http.StatusUnauthorized)
		r.Response.WriteJson(g.Map{"code": 401, "message": err.Error()})
		return
	}
	var body struct {
		UploadId    string `json:"upload_id"`
		Path        string `json:"path"`
		TotalParts  int    `json:"total_parts"`
		Public      bool   `json:"public"`
		ContentType string `json:"content_type"`
		SHA256      string `json:"sha256"`
	}
	if err = r.Parse(&body); err != nil {
		r.Response.WriteHeader(http.StatusBadRequest)
		r.Response.WriteJson(g.Map{"code": 400, "message": "请求体 JSON 格式无效"})
		return
	}
	if strings.TrimSpace(body.UploadId) == "" || strings.TrimSpace(body.Path) == "" {
		r.Response.WriteHeader(http.StatusBadRequest)
		r.Response.WriteJson(g.Map{"code": 400, "message": "upload_id 与 path 不能为空"})
		return
	}
	startedAt := time.Now()
	receipt, err := artifactSvc.CompleteChunkedUpload(r.Context(), appID, artifact.UploadTargetFile, body.UploadId, body.TotalParts, body.SHA256)
	if err != nil {
		writeUploadErr(r, err)
		return
	}
	raw, relPath, err := artifactSvc.LoadUploadedArchive(r.Context(), appID, artifact.UploadTargetFile, body.UploadId)
	if err != nil {
		writeUploadErr(r, err)
		return
	}
	defer artifactSvc.DeleteUploadedArchive(r.Context(), relPath)

	meter := billing.DefaultMeter()
	ownerMeta, _ := meter.ResolveAppOwnerMeta(r.Context(), appID)
	if ownerMeta != nil {
		if reason := meter.CheckCapacityIncoming(r.Context(), ownerMeta.OwnerUserID, appID, billing.CheckKindStorageUpload, int64(len(raw))); reason != nil {
			r.Response.WriteHeader(reason.HTTPStatus)
			r.Response.WriteJson(g.Map{"code": reason.HTTPStatus, "message": reason.Message})
			return
		}
	}
	ct := strings.TrimSpace(body.ContentType)
	if strings.HasPrefix(strings.ToLower(ct), "application/octet-stream") {
		ct = ""
	}
	item, err := storageSvc.PutFile(r.Context(), appID, body.Path, raw, ct, body.Public)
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
	r.Response.WriteJson(g.Map{
		"code":    0,
		"message": "",
		"data": g.Map{
			"file":        item,
			"total_parts": receipt.TotalParts,
		},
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
