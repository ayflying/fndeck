package cmd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/ghttp"

	"github.com/ayflying/fndeck/server/internal/service/appdata"
	"github.com/ayflying/fndeck/server/internal/service/appstorage"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
	"github.com/ayflying/fndeck/server/internal/service/sysconfig"
	"github.com/ayflying/fndeck/server/internal/service/telemetry"
)

const presignedFileUploadPrefix = "fup_"

type presignedFileUploadToken struct {
	AppID             int64  `json:"a"`
	FilePath          string `json:"f"`
	ContentType       string `json:"c,omitempty"`
	IsPublic          bool   `json:"p,omitempty"`
	UploadID          string `json:"u"`
	Mode              string `json:"m"`
	MaxTotalBytes     int64  `json:"x,omitempty"`
	MaxDirectPutBytes int64  `json:"d,omitempty"`
	ExpiresUnix       int64  `json:"e"`
}

// registerFileUploadRoutes 注册仿 S3 的云存储分片上传接口（支持 S3 原生零拷贝 Multipart、
// 小分片 8 并发直写目标键与异步清理）以及客户端预签名直传入口 /files/uploads/:token（彻底绕开应用容器代理）。
func registerFileUploadRoutes(s *ghttp.Server, group *ghttp.RouterGroup, storageSvc *appstorage.Service, artifactSvc *artifact.Service) {
	// 1. 业务后端（凭 FNDECK_DATA_TOKEN）调用的 S3 风格分片接口
	group.POST("/multipart", func(r *ghttp.Request) {
		handleDataFileMultipartInit(r)
	})
	group.PUT("/multipart", func(r *ghttp.Request) {
		handleDataFileMultipartPart(r, artifactSvc)
	})
	group.POST("/multipart/complete", func(r *ghttp.Request) {
		handleDataFileMultipartComplete(r, storageSvc, artifactSvc)
	})
	group.DELETE("/multipart", func(r *ghttp.Request) {
		handleDataFileMultipartAbort(r, artifactSvc)
	})

	// 2. 业务后端（凭 FNDECK_DATA_TOKEN）签发仿 S3 预签名直传链接，供浏览器/外部客户端直传 Hub/对象存储
	group.POST("/presign", func(r *ghttp.Request) {
		handleDataFilePresign(r)
	})

	// 3. 公开预签名直传入口（无需 FNDECK_DATA_TOKEN，带 CORS 支持浏览器直传，彻底绕开应用 Bun/Node 容器）
	presignHandler := func(r *ghttp.Request) {
		handlePresignedFileUpload(r, storageSvc, artifactSvc)
	}
	s.BindHandler("OPTIONS:/files/uploads/:token", presignHandler)
	s.BindHandler("PUT:/files/uploads/:token", presignHandler)
	s.BindHandler("POST:/files/uploads/:token", presignHandler)
	s.BindHandler("DELETE:/files/uploads/:token", presignHandler)
}

func handleDataFileMultipartInit(r *ghttp.Request) {
	appID, err := appdata.MustDataAppID(r.Context())
	if err != nil {
		r.Response.WriteHeader(http.StatusUnauthorized)
		r.Response.WriteJson(g.Map{"code": 401, "message": err.Error()})
		return
	}
	var body struct {
		Path        string `json:"path"`
		ContentType string `json:"content_type"`
		Public      bool   `json:"public"`
		PartSize    int64  `json:"part_size"`
		SizeBytes   int64  `json:"size_bytes"`
	}
	if len(r.GetBody()) > 0 {
		_ = json.Unmarshal(r.GetBody(), &body)
	}

	targetMode := predictMultipartMode(body.Path, body.PartSize)
	eq := resolveEffectiveFileUploadQuota(r.Context(), appID, targetMode)
	if statusCode, quotaErr := validateRequestedUploadSize(body.SizeBytes, eq); quotaErr != nil {
		r.Response.WriteHeader(statusCode)
		r.Response.WriteJson(g.Map{"code": statusCode, "message": quotaErr.Error()})
		return
	}

	uploadID, mode, recChunk, expiresAt, err := initFileMultipartSession(r.Context(), appID, body.Path, body.ContentType, body.Public, body.PartSize, eq.MaxTotalBytes, artifact.DefaultUploadTTL)
	if err != nil {
		writeUploadErr(r, err)
		return
	}
	if mode != targetMode {
		eq = resolveEffectiveFileUploadQuota(r.Context(), appID, mode)
	}
	r.Response.WriteJson(g.Map{
		"code":    0,
		"message": "",
		"data": g.Map{
			"upload_id":                uploadID,
			"mode":                     mode,
			"recommended_chunk_bytes":  clampRecommendedChunk(recChunk, eq.MaxTotalBytes),
			"min_s3_native_part_bytes": artifact.S3MinMultipartPartBytes,
			"max_part_bytes":           eq.MaxPartBytes,
			"max_parts":                artifact.MaxUploadParts,
			"max_total_bytes":          eq.MaxTotalBytes,
			"max_direct_put_bytes":     eq.MaxDirectPutBytes,
			"storage_quota_bytes":      eq.StorageQuota.QuotaBytes,
			"storage_used_bytes":       eq.StorageQuota.UsedBytes,
			"storage_remaining_bytes":  eq.StorageQuota.RemainingBytes,
			"expires_at":               expiresAt.Format(time.RFC3339),
		},
	})
}

type effectiveFileUploadQuota struct {
	BaseMaxTotalBytes int64
	MaxTotalBytes     int64
	MaxDirectPutBytes int64
	MaxPartBytes      int64
	StorageQuota      billing.AppCloudStorageQuota
}

// effectiveMultipartMaxBytes 按上传模式返回平台单文件硬上限：
// - S3 原生零拷贝 Multipart 或本地流式拼接均不缓冲整文件入内存，硬上限 2GB；
// - S3 小分片（<5MiB）降级内存合并保留 256MB 安全上限。
func effectiveMultipartMaxBytes(mode string) int64 {
	if mode == "s3_native" {
		return appstorage.MaxMultipartFileBytes
	}
	if _, ok := artifact.DefaultStore().(artifact.StreamAssembleStore); ok {
		return appstorage.MaxMultipartFileBytes
	}
	return appstorage.MaxS3FallbackChunkedFileBytes
}

func predictMultipartMode(rawPath string, partSize int64) string {
	if artifact.SupportsS3NativeMultipart() && strings.TrimSpace(rawPath) != "" && partSize >= artifact.S3MinMultipartPartBytes {
		return "s3_native"
	}
	return "chunked"
}

// resolveEffectiveFileUploadQuota 结合平台单文件硬上限（2GB / 256MB / 100MB）与应用套餐实时云存储剩余空间，
// 计算本次上传允许的最大文件体积、单次直传上限与单片上限，确保套餐空间受限时直接收敛为剩余空间。
func resolveEffectiveFileUploadQuota(ctx context.Context, appID int64, mode string) effectiveFileUploadQuota {
	baseMax := effectiveMultipartMaxBytes(mode)
	sq := billing.DefaultMeter().GetAppCloudStorageQuota(ctx, appID)
	maxTotal := billing.ClampUploadLimitByQuota(baseMax, sq)
	maxDirect := billing.ClampUploadLimitByQuota(int64(appstorage.MaxSingleFileBytes), sq)
	maxPart := int64(artifact.MaxUploadPartBytes)
	if sq.Limited && maxTotal <= 0 {
		maxPart = 0
	} else if maxTotal > 0 && maxPart > maxTotal {
		maxPart = maxTotal
	}
	return effectiveFileUploadQuota{
		BaseMaxTotalBytes: baseMax,
		MaxTotalBytes:     maxTotal,
		MaxDirectPutBytes: maxDirect,
		MaxPartBytes:      maxPart,
		StorageQuota:      sq,
	}
}

func clampRecommendedChunk(recChunk int, maxTotal int64) int {
	if maxTotal > 0 && int64(recChunk) > maxTotal {
		return int(maxTotal)
	}
	return recChunk
}

func validateRequestedUploadSize(declaredBytes int64, eq effectiveFileUploadQuota) (int, error) {
	sq := eq.StorageQuota
	if sq.Limited && sq.RemainingBytes <= 0 {
		return http.StatusTooManyRequests, fmt.Errorf(
			"当前应用套餐「%s」云存储空间已用尽（上限 %s，已用 %s），请清理旧文件、开启「超额转按量」或升级套餐",
			sq.PlanName,
			artifact.FormatUploadBytes(sq.QuotaBytes),
			artifact.FormatUploadBytes(sq.UsedBytes),
		)
	}
	if declaredBytes > 0 {
		if sq.Limited && declaredBytes > sq.RemainingBytes {
			return http.StatusTooManyRequests, fmt.Errorf(
				"待上传文件大小（%s）超出当前套餐「%s」云存储剩余空间（%s），请清理旧文件、开启「超额转按量」或升级套餐",
				artifact.FormatUploadBytes(declaredBytes),
				sq.PlanName,
				artifact.FormatUploadBytes(sq.RemainingBytes),
			)
		}
		if eq.BaseMaxTotalBytes > 0 && declaredBytes > eq.BaseMaxTotalBytes {
			return http.StatusRequestEntityTooLarge, fmt.Errorf(
				"单文件大小（%s）超出平台上限（最大 %s）",
				artifact.FormatUploadBytes(declaredBytes),
				artifact.FormatUploadBytes(eq.BaseMaxTotalBytes),
			)
		}
	}
	return http.StatusOK, nil
}

// initFileMultipartSession 智能选择传输模式：
// - 当底层为 S3 兼容存储、已指定目标 path 且 part_size >= 5MiB 时，直接开启 S3 原生零拷贝 Multipart（s3m_）；
// - 其余场景（例如需穿透 1MB 反代的小分片或本地卷）签发通用分片票据（upl_），合并时走流式/并发直写目标键。
func initFileMultipartSession(
	ctx context.Context,
	appID int64,
	rawPath, contentType string,
	isPublic bool,
	partSize int64,
	maxTotalBytes int64,
	ttl time.Duration,
) (uploadID, mode string, recChunk int, expiresAt time.Time, err error) {
	if ttl <= 0 {
		ttl = artifact.DefaultUploadTTL
	}
	if ttl > 60*time.Minute {
		ttl = 60 * time.Minute
	}
	trimmedPath := strings.TrimSpace(rawPath)
	if artifact.SupportsS3NativeMultipart() && trimmedPath != "" && partSize >= artifact.S3MinMultipartPartBytes {
		cleanPath, normErr := appstorage.NormalizeFilePath(trimmedPath)
		if normErr != nil {
			return "", "", 0, time.Time{}, normErr
		}
		storageKey := appstorage.BuildStorageKey(appID, cleanPath)
		ticket, s3Err := artifact.InitS3NativeMultipartWithLimit(ctx, appID, cleanPath, storageKey, contentType, isPublic, maxTotalBytes, ttl)
		if s3Err != nil {
			return "", "", 0, time.Time{}, s3Err
		}
		return ticket.UploadID, "s3_native", artifact.S3MinMultipartPartBytes, ticket.ExpiresAt, nil
	}

	ticket, err := artifact.IssueUploadTicket(appID, artifact.UploadTargetFile, ttl)
	if err != nil {
		return "", "", 0, time.Time{}, err
	}
	return ticket.UploadID, "chunked", artifact.RecommendedUploadChunkBytes, ticket.ExpiresAt, nil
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
	if uploadID == "" {
		uploadID = strings.TrimSpace(q.Get("uploadId"))
	}
	partStr := strings.TrimSpace(q.Get("part"))
	if partStr == "" {
		partStr = strings.TrimSpace(q.Get("partNumber"))
	}
	partNum, convErr := strconv.Atoi(partStr)
	if uploadID == "" || convErr != nil || partNum < 1 {
		r.Response.WriteHeader(http.StatusBadRequest)
		r.Response.WriteJson(g.Map{"code": 400, "message": "请提供有效的 upload_id 与正整数分片序号 part（或 partNumber）"})
		return
	}

	mode := "chunked"
	var tokenMax int64
	if artifact.IsS3NativeUploadID(uploadID) {
		mode = "s3_native"
		tokenMax, err = artifact.InspectS3NativeMultipartMaxBytes(appID, uploadID)
		if err != nil {
			writeUploadErr(r, err)
			return
		}
	}
	effectiveMax, partLimit, eq, statusCode, limitErr := resolveLivePartBudget(r.Context(), appID, mode, tokenMax)
	if limitErr != nil {
		r.Response.WriteHeader(statusCode)
		r.Response.WriteJson(g.Map{"code": statusCode, "message": limitErr.Error()})
		return
	}
	raw, statusCode, readErr := readFileUploadBody(r.Request, partLimit, eq.StorageQuota.Limited && partLimit == eq.StorageQuota.RemainingBytes)
	if readErr != nil {
		r.Response.WriteHeader(statusCode)
		r.Response.WriteJson(g.Map{"code": statusCode, "message": readErr.Error()})
		return
	}
	if projected, budgetErr := artifact.CheckUploadPartBudget(r.Context(), uploadID, partNum, int64(len(raw)), effectiveMax); budgetErr != nil {
		st := http.StatusRequestEntityTooLarge
		if eq.StorageQuota.Limited && projected > eq.StorageQuota.RemainingBytes {
			st = http.StatusTooManyRequests
		}
		r.Response.WriteHeader(st)
		r.Response.WriteJson(g.Map{"code": st, "message": budgetErr.Error()})
		return
	}

	var receipt *artifact.UploadPartReceipt
	if artifact.IsS3NativeUploadID(uploadID) {
		receipt, err = artifact.UploadS3NativePart(r.Context(), appID, uploadID, partNum, raw)
	} else {
		receipt, err = artifactSvc.SaveUploadPart(r.Context(), appID, artifact.UploadTargetFile, uploadID, partNum, raw)
	}
	if err != nil {
		writeUploadErr(r, err)
		return
	}
	artifact.RecordUploadPartSize(r.Context(), uploadID, partNum, int64(len(raw)))
	if receipt.ETag != "" {
		r.Response.Header().Set("ETag", receipt.ETag)
	}
	r.Response.WriteJson(g.Map{"code": 0, "message": "", "data": receipt})
}

func resolveLivePartBudget(ctx context.Context, appID int64, mode string, tokenMaxBytes int64) (effectiveMax, partLimit int64, eq effectiveFileUploadQuota, statusCode int, err error) {
	eq = resolveEffectiveFileUploadQuota(ctx, appID, mode)
	if statusCode, err = validateRequestedUploadSize(0, eq); err != nil {
		return 0, 0, eq, statusCode, err
	}
	effectiveMax = eq.MaxTotalBytes
	if tokenMaxBytes > 0 && (effectiveMax <= 0 || tokenMaxBytes < effectiveMax) {
		effectiveMax = tokenMaxBytes
	}
	partLimit = int64(artifact.MaxUploadPartBytes)
	if effectiveMax > 0 && partLimit > effectiveMax {
		partLimit = effectiveMax
	}
	return effectiveMax, partLimit, eq, http.StatusOK, nil
}

type completeFileMultipartReq struct {
	UploadId    string                     `json:"upload_id"`
	Path        string                     `json:"path"`
	TotalParts  int                        `json:"total_parts"`
	Parts       []artifact.S3CompletedPart `json:"parts"`
	Public      bool                       `json:"public"`
	ContentType string                     `json:"content_type"`
	SHA256      string                     `json:"sha256"`
	SizeBytes   int64                      `json:"size_bytes"`
}

func handleDataFileMultipartComplete(r *ghttp.Request, storageSvc *appstorage.Service, artifactSvc *artifact.Service) {
	appID, err := appdata.MustDataAppID(r.Context())
	if err != nil {
		r.Response.WriteHeader(http.StatusUnauthorized)
		r.Response.WriteJson(g.Map{"code": 401, "message": err.Error()})
		return
	}
	var body completeFileMultipartReq
	if err = r.Parse(&body); err != nil {
		r.Response.WriteHeader(http.StatusBadRequest)
		r.Response.WriteJson(g.Map{"code": 400, "message": "请求体 JSON 格式无效"})
		return
	}
	item, totalParts, statusCode, err := completeFileMultipartAndCommit(r.Context(), appID, body, storageSvc, artifactSvc, r.Method, r.URL.Path)
	if err != nil {
		r.Response.WriteHeader(statusCode)
		r.Response.WriteJson(g.Map{"code": statusCode, "message": err.Error()})
		return
	}
	r.Response.WriteJson(g.Map{
		"code":    0,
		"message": "",
		"data": g.Map{
			"file":        item,
			"total_parts": totalParts,
		},
	})
}

// completeFileMultipartAndCommit 统一执行分片合并、配额检查、元数据提交与计费上报：
// 1. 脱离客户端短超时上下文（WithoutCancel + 120s 上限），避免代理 10s 断连误杀正常落盘；
// 2. S3 原生模式零拷贝直合并；通用分片模式直接合并写入最终 files/app_<id>/<path>，不再经过 tmp-uploads 二次搬运。
func completeFileMultipartAndCommit(
	reqCtx context.Context,
	appID int64,
	body completeFileMultipartReq,
	storageSvc *appstorage.Service,
	artifactSvc *artifact.Service,
	httpMethod, httpPath string,
) (*appstorage.FileItemView, int, int, error) {
	uploadID := strings.TrimSpace(body.UploadId)
	if uploadID == "" {
		return nil, 0, http.StatusBadRequest, fmt.Errorf("upload_id 不能为空")
	}

	// 保护关键合并落盘不受上游短空闲超时中途掐断
	mergeCtx, cancel := context.WithTimeout(context.WithoutCancel(reqCtx), 120*time.Second)
	defer cancel()
	defer artifact.ClearUploadPartTracker(mergeCtx, uploadID)

	startedAt := time.Now()
	meter := billing.DefaultMeter()
	ownerMeta, _ := meter.ResolveAppOwnerMeta(mergeCtx, appID)

	var (
		cleanPath   string
		storageKey  string
		sizeBytes   int64
		shaHex      string
		contentType = strings.TrimSpace(body.ContentType)
		isPublic    = body.Public
		totalParts  = body.TotalParts
	)

	if artifact.IsS3NativeUploadID(uploadID) {
		pFile, pKey, pCT, pPub, _, err := artifact.InspectS3NativeMultipart(appID, uploadID)
		if err != nil {
			return nil, 0, http.StatusForbidden, err
		}
		if strings.TrimSpace(body.Path) == "" {
			cleanPath = pFile
		} else {
			norm, normErr := appstorage.NormalizeFilePath(body.Path)
			if normErr != nil {
				return nil, 0, http.StatusBadRequest, normErr
			}
			cleanPath = norm
		}
		if cleanPath == "" {
			return nil, 0, http.StatusBadRequest, fmt.Errorf("path 不能为空")
		}
		if contentType == "" {
			contentType = pCT
		}
		if !body.Public && pPub {
			isPublic = pPub
		}
		eq := resolveEffectiveFileUploadQuota(mergeCtx, appID, "s3_native")
		if statusCode, quotaErr := validateRequestedUploadSize(body.SizeBytes, eq); quotaErr != nil {
			return nil, 0, statusCode, quotaErr
		}
		if ownerMeta != nil {
			if reason := meter.CheckCapacityIncoming(mergeCtx, ownerMeta.OwnerUserID, appID, billing.CheckKindStorageUpload, body.SizeBytes); reason != nil {
				return nil, 0, reason.HTTPStatus, fmt.Errorf("%s", reason.Message)
			}
		}
		doneKey, err := artifact.CompleteS3NativeMultipart(mergeCtx, appID, uploadID, body.Parts)
		if err != nil {
			return nil, 0, http.StatusBadRequest, err
		}
		storageKey = doneKey
		if storageKey == "" {
			storageKey = pKey
		}
		sizeBytes = body.SizeBytes
		// 通过对象存储 HeadObject 零流量核验合并后的真实字节数，防止客户端虚报或省略 size_bytes 绕过配额/2GB 上限
		if realSize, statErr := artifact.StatObjectSize(mergeCtx, storageKey); statErr == nil && realSize >= 0 {
			sizeBytes = realSize
		}
		if sizeBytes > appstorage.MaxMultipartFileBytes {
			_ = artifact.DefaultStore().Delete(mergeCtx, storageKey)
			return nil, 0, http.StatusRequestEntityTooLarge, fmt.Errorf("单文件大小（%s）超出平台上限（最大 %s）", artifact.FormatUploadBytes(sizeBytes), artifact.FormatUploadBytes(appstorage.MaxMultipartFileBytes))
		}
		if statusCode, quotaErr := validateRequestedUploadSize(sizeBytes, resolveEffectiveFileUploadQuota(mergeCtx, appID, "s3_native")); quotaErr != nil {
			_ = artifact.DefaultStore().Delete(mergeCtx, storageKey)
			return nil, 0, statusCode, quotaErr
		}
		if ownerMeta != nil {
			if reason := meter.CheckCapacityIncoming(mergeCtx, ownerMeta.OwnerUserID, appID, billing.CheckKindStorageUpload, sizeBytes); reason != nil {
				_ = artifact.DefaultStore().Delete(mergeCtx, storageKey)
				return nil, 0, reason.HTTPStatus, fmt.Errorf("%s", reason.Message)
			}
		}
		shaHex = strings.TrimSpace(body.SHA256)
		totalParts = len(body.Parts)
	} else {
		if strings.TrimSpace(body.Path) == "" {
			return nil, 0, http.StatusBadRequest, fmt.Errorf("upload_id 与 path 不能为空")
		}
		norm, normErr := appstorage.NormalizeFilePath(body.Path)
		if normErr != nil {
			return nil, 0, http.StatusBadRequest, normErr
		}
		cleanPath = norm
		if totalParts <= 0 && len(body.Parts) > 0 {
			totalParts = len(body.Parts)
		}
		storageKey = appstorage.BuildStorageKey(appID, cleanPath)
		eq := resolveEffectiveFileUploadQuota(mergeCtx, appID, "chunked")
		if statusCode, quotaErr := validateRequestedUploadSize(body.SizeBytes, eq); quotaErr != nil {
			return nil, 0, statusCode, quotaErr
		}
		if ownerMeta != nil && body.SizeBytes > 0 {
			if reason := meter.CheckCapacityIncoming(mergeCtx, ownerMeta.OwnerUserID, appID, billing.CheckKindStorageUpload, body.SizeBytes); reason != nil {
				return nil, 0, reason.HTTPStatus, fmt.Errorf("%s", reason.Message)
			}
		}
		sz, sumHex, asmErr := artifactSvc.AssembleFileUploadDirect(
			mergeCtx,
			appID,
			uploadID,
			totalParts,
			body.SHA256,
			storageKey,
			eq.MaxTotalBytes,
		)
		if asmErr != nil {
			return nil, 0, http.StatusBadRequest, asmErr
		}
		sizeBytes = sz
		shaHex = sumHex
		if ownerMeta != nil {
			if reason := meter.CheckCapacityIncoming(mergeCtx, ownerMeta.OwnerUserID, appID, billing.CheckKindStorageUpload, sizeBytes); reason != nil {
				_ = artifact.DefaultStore().Delete(mergeCtx, storageKey)
				return nil, 0, reason.HTTPStatus, fmt.Errorf("%s", reason.Message)
			}
		}
	}

	if strings.HasPrefix(strings.ToLower(contentType), "application/octet-stream") {
		contentType = ""
	}
	item, err := storageSvc.CommitStoredFile(mergeCtx, appID, cleanPath, storageKey, sizeBytes, shaHex, contentType, isPublic)
	if err != nil {
		return nil, 0, http.StatusBadRequest, err
	}
	meter.RecordStorageUpload(mergeCtx, appID, 1)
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
			Method:      httpMethod,
			Path:        httpPath,
			Status:      http.StatusOK,
			LatencyMs:   float64(time.Since(startedAt).Microseconds()) / 1000.0,
		})
	}
	return item, totalParts, http.StatusOK, nil
}

func handleDataFileMultipartAbort(r *ghttp.Request, artifactSvc *artifact.Service) {
	appID, err := appdata.MustDataAppID(r.Context())
	if err != nil {
		r.Response.WriteHeader(http.StatusUnauthorized)
		r.Response.WriteJson(g.Map{"code": 401, "message": err.Error()})
		return
	}
	q := r.Request.URL.Query()
	uploadID := strings.TrimSpace(q.Get("upload_id"))
	if uploadID == "" {
		uploadID = strings.TrimSpace(q.Get("uploadId"))
	}
	if uploadID == "" {
		r.Response.WriteHeader(http.StatusBadRequest)
		r.Response.WriteJson(g.Map{"code": 400, "message": "upload_id 不能为空"})
		return
	}
	maxParts, _ := strconv.Atoi(strings.TrimSpace(q.Get("total_parts")))
	if err := artifactSvc.AbortChunkedUpload(r.Context(), appID, artifact.UploadTargetFile, uploadID, maxParts); err != nil {
		writeUploadErr(r, err)
		return
	}
	r.Response.WriteJson(g.Map{"code": 0, "message": "", "data": g.Map{"aborted": true}})
}

// handleDataFilePresign 签发仿 S3 预签名上传链接，供应用前端浏览器直接上传文件/分片至 Hub，
// 完全绕开业务应用容器代理（零容器内存占用、零 Bun/Node 代理超时风险）。
func handleDataFilePresign(r *ghttp.Request) {
	appID, err := appdata.MustDataAppID(r.Context())
	if err != nil {
		r.Response.WriteHeader(http.StatusUnauthorized)
		r.Response.WriteJson(g.Map{"code": 401, "message": err.Error()})
		return
	}
	var body struct {
		Path        string `json:"path"`
		Public      bool   `json:"public"`
		ContentType string `json:"content_type"`
		TTLSeconds  int    `json:"ttl_seconds"`
		PartSize    int64  `json:"part_size"`
		SizeBytes   int64  `json:"size_bytes"`
	}
	if err = r.Parse(&body); err != nil {
		r.Response.WriteHeader(http.StatusBadRequest)
		r.Response.WriteJson(g.Map{"code": 400, "message": "请求体 JSON 格式无效"})
		return
	}
	cleanPath, err := appstorage.NormalizeFilePath(body.Path)
	if err != nil {
		r.Response.WriteHeader(http.StatusBadRequest)
		r.Response.WriteJson(g.Map{"code": 400, "message": err.Error()})
		return
	}
	targetMode := predictMultipartMode(cleanPath, body.PartSize)
	eq := resolveEffectiveFileUploadQuota(r.Context(), appID, targetMode)
	if statusCode, quotaErr := validateRequestedUploadSize(body.SizeBytes, eq); quotaErr != nil {
		r.Response.WriteHeader(statusCode)
		r.Response.WriteJson(g.Map{"code": statusCode, "message": quotaErr.Error()})
		return
	}
	ttl := artifact.DefaultUploadTTL
	if body.TTLSeconds > 0 {
		ttl = time.Duration(body.TTLSeconds) * time.Second
	}
	uploadID, mode, recChunk, expiresAt, err := initFileMultipartSession(r.Context(), appID, cleanPath, body.ContentType, body.Public, body.PartSize, eq.MaxTotalBytes, ttl)
	if err != nil {
		writeUploadErr(r, err)
		return
	}
	if mode != targetMode {
		eq = resolveEffectiveFileUploadQuota(r.Context(), appID, mode)
	}
	token, err := sealPresignedFileUploadToken(presignedFileUploadToken{
		AppID:             appID,
		FilePath:          cleanPath,
		ContentType:       strings.TrimSpace(body.ContentType),
		IsPublic:          body.Public,
		UploadID:          uploadID,
		Mode:              mode,
		MaxTotalBytes:     eq.MaxTotalBytes,
		MaxDirectPutBytes: eq.MaxDirectPutBytes,
		ExpiresUnix:       expiresAt.Unix(),
	})
	if err != nil {
		r.Response.WriteHeader(http.StatusInternalServerError)
		r.Response.WriteJson(g.Map{"code": 500, "message": err.Error()})
		return
	}

	baseURL := resolveHubPublicURL(r.Request)
	uploadURL := fmt.Sprintf("%s/files/uploads/%s", baseURL, url.PathEscape(token))
	respData := g.Map{
		"upload_id":                uploadID,
		"mode":                     mode,
		"upload_url":               uploadURL,
		"part_url_template":        uploadURL + "?part={1..N}",
		"complete_url":             uploadURL + "?complete=1",
		"abort_url":                uploadURL,
		"recommended_chunk_bytes":  clampRecommendedChunk(recChunk, eq.MaxTotalBytes),
		"min_s3_native_part_bytes": artifact.S3MinMultipartPartBytes,
		"max_part_bytes":           eq.MaxPartBytes,
		"max_parts":                artifact.MaxUploadParts,
		"max_total_bytes":          eq.MaxTotalBytes,
		"max_direct_put_bytes":     eq.MaxDirectPutBytes,
		"storage_quota_bytes":      eq.StorageQuota.QuotaBytes,
		"storage_used_bytes":       eq.StorageQuota.UsedBytes,
		"storage_remaining_bytes":  eq.StorageQuota.RemainingBytes,
		"expires_at":               expiresAt.Format(time.RFC3339),
	}
	if body.Public {
		respData["public_url"] = fmt.Sprintf("%s/files/%d/%s", baseURL, appID, encodeFileURLPath(cleanPath))
	}
	r.Response.WriteJson(g.Map{"code": 0, "message": "", "data": respData})
}

func handlePresignedFileUpload(r *ghttp.Request, storageSvc *appstorage.Service, artifactSvc *artifact.Service) {
	// 浏览器跨子域直传必须放行标准 CORS 预检与 ETag 暴露头
	h := r.Response.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Methods", "PUT, POST, DELETE, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Content-Type, Content-MD5, X-Requested-With")
	h.Set("Access-Control-Expose-Headers", "ETag")
	if r.Method == http.MethodOptions {
		r.Response.WriteHeader(http.StatusNoContent)
		return
	}

	token := strings.TrimSpace(r.GetRouter("token").String())
	p, err := openPresignedFileUploadToken(token)
	if err != nil {
		r.Response.WriteHeader(http.StatusForbidden)
		r.Response.WriteJson(g.Map{"code": 403, "message": err.Error()})
		return
	}

	q := r.Request.URL.Query()
	// 分支 1：DELETE 取消上传
	if r.Method == http.MethodDelete {
		maxParts, _ := strconv.Atoi(strings.TrimSpace(q.Get("total_parts")))
		if err := artifactSvc.AbortChunkedUpload(r.Context(), p.AppID, artifact.UploadTargetFile, p.UploadID, maxParts); err != nil {
			writeUploadErr(r, err)
			return
		}
		r.Response.WriteJson(g.Map{"code": 0, "message": "", "data": g.Map{"aborted": true}})
		return
	}

	// 分支 2：分片完成合并（?complete=1|true）
	if comp := strings.ToLower(strings.TrimSpace(q.Get("complete"))); comp == "1" || comp == "true" {
		var body completeFileMultipartReq
		if len(r.GetBody()) > 0 {
			_ = json.Unmarshal(r.GetBody(), &body)
		}
		body.UploadId = p.UploadID
		body.Path = p.FilePath
		body.Public = p.IsPublic
		if body.ContentType == "" {
			body.ContentType = p.ContentType
		}
		if body.TotalParts <= 0 {
			body.TotalParts, _ = strconv.Atoi(strings.TrimSpace(q.Get("total_parts")))
		}
		if body.SHA256 == "" {
			body.SHA256 = strings.TrimSpace(q.Get("sha256"))
		}
		if body.SizeBytes <= 0 {
			body.SizeBytes, _ = strconv.ParseInt(strings.TrimSpace(q.Get("size_bytes")), 10, 64)
		}
		item, totalParts, statusCode, err := completeFileMultipartAndCommit(r.Context(), p.AppID, body, storageSvc, artifactSvc, r.Method, r.URL.Path)
		if err != nil {
			r.Response.WriteHeader(statusCode)
			r.Response.WriteJson(g.Map{"code": statusCode, "message": err.Error()})
			return
		}
		r.Response.WriteJson(g.Map{
			"code":    0,
			"message": "",
			"data": g.Map{
				"file":        item,
				"total_parts": totalParts,
			},
		})
		return
	}

	// 分支 3：上传单个分片（?part=1..N 或 ?partNumber=1..N）
	partStr := strings.TrimSpace(q.Get("part"))
	if partStr == "" {
		partStr = strings.TrimSpace(q.Get("partNumber"))
	}
	if partStr != "" {
		partNum, convErr := strconv.Atoi(partStr)
		if convErr != nil || partNum < 1 {
			r.Response.WriteHeader(http.StatusBadRequest)
			r.Response.WriteJson(g.Map{"code": 400, "message": "分片序号 part 必须为正整数"})
			return
		}
		mode := p.Mode
		if mode == "" {
			if artifact.IsS3NativeUploadID(p.UploadID) {
				mode = "s3_native"
			} else {
				mode = "chunked"
			}
		}
		effectiveMax, partLimit, eq, statusCode, limitErr := resolveLivePartBudget(r.Context(), p.AppID, mode, p.MaxTotalBytes)
		if limitErr != nil {
			r.Response.WriteHeader(statusCode)
			r.Response.WriteJson(g.Map{"code": statusCode, "message": limitErr.Error()})
			return
		}
		raw, statusCode, readErr := readFileUploadBody(r.Request, partLimit, eq.StorageQuota.Limited && partLimit == eq.StorageQuota.RemainingBytes)
		if readErr != nil {
			r.Response.WriteHeader(statusCode)
			r.Response.WriteJson(g.Map{"code": statusCode, "message": readErr.Error()})
			return
		}
		if projected, budgetErr := artifact.CheckUploadPartBudget(r.Context(), p.UploadID, partNum, int64(len(raw)), effectiveMax); budgetErr != nil {
			st := http.StatusRequestEntityTooLarge
			if eq.StorageQuota.Limited && projected > eq.StorageQuota.RemainingBytes {
				st = http.StatusTooManyRequests
			}
			r.Response.WriteHeader(st)
			r.Response.WriteJson(g.Map{"code": st, "message": budgetErr.Error()})
			return
		}
		var receipt *artifact.UploadPartReceipt
		if artifact.IsS3NativeUploadID(p.UploadID) {
			receipt, err = artifact.UploadS3NativePart(r.Context(), p.AppID, p.UploadID, partNum, raw)
		} else {
			receipt, err = artifactSvc.SaveUploadPart(r.Context(), p.AppID, artifact.UploadTargetFile, p.UploadID, partNum, raw)
		}
		if err != nil {
			writeUploadErr(r, err)
			return
		}
		artifact.RecordUploadPartSize(r.Context(), p.UploadID, partNum, int64(len(raw)))
		if receipt.ETag != "" {
			r.Response.Header().Set("ETag", receipt.ETag)
		}
		r.Response.WriteJson(g.Map{"code": 0, "message": "", "data": receipt})
		return
	}

	// 分支 4：单文件一次性直传（不带 part/complete）
	eq := resolveEffectiveFileUploadQuota(r.Context(), p.AppID, "chunked")
	if statusCode, quotaErr := validateRequestedUploadSize(0, eq); quotaErr != nil {
		r.Response.WriteHeader(statusCode)
		r.Response.WriteJson(g.Map{"code": statusCode, "message": quotaErr.Error()})
		return
	}
	directLimit := eq.MaxDirectPutBytes
	if p.MaxDirectPutBytes > 0 && (directLimit <= 0 || p.MaxDirectPutBytes < directLimit) {
		directLimit = p.MaxDirectPutBytes
	}
	raw, statusCode, readErr := readFileUploadBody(r.Request, directLimit, eq.StorageQuota.Limited && directLimit == eq.StorageQuota.RemainingBytes)
	if readErr != nil {
		r.Response.WriteHeader(statusCode)
		r.Response.WriteJson(g.Map{"code": statusCode, "message": readErr.Error()})
		return
	}
	startedAt := time.Now()
	meter := billing.DefaultMeter()
	ownerMeta, _ := meter.ResolveAppOwnerMeta(r.Context(), p.AppID)
	if ownerMeta != nil {
		if reason := meter.CheckCapacityIncoming(r.Context(), ownerMeta.OwnerUserID, p.AppID, billing.CheckKindStorageUpload, int64(len(raw))); reason != nil {
			r.Response.WriteHeader(reason.HTTPStatus)
			r.Response.WriteJson(g.Map{"code": reason.HTTPStatus, "message": reason.Message})
			return
		}
	}
	ct := p.ContentType
	if ct == "" {
		ct = strings.TrimSpace(r.Header.Get("Content-Type"))
		if strings.HasPrefix(strings.ToLower(ct), "application/octet-stream") || strings.HasPrefix(strings.ToLower(ct), "multipart/form-data") {
			ct = ""
		}
	}
	item, err := storageSvc.PutFile(r.Context(), p.AppID, p.FilePath, raw, ct, p.IsPublic)
	if err != nil {
		r.Response.WriteHeader(http.StatusBadRequest)
		r.Response.WriteJson(g.Map{"code": 400, "message": err.Error()})
		return
	}
	meter.RecordStorageUpload(r.Context(), p.AppID, 1)
	if ownerMeta != nil {
		telemetry.Default().RecordUsageEvent(telemetry.UsageEventRecord{
			UserID:      ownerMeta.OwnerUserID,
			WorkspaceID: ownerMeta.WorkspaceID,
			AppID:       p.AppID,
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
}

func sealPresignedFileUploadToken(p presignedFileUploadToken) (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	sealed, err := crypto.EncryptSecret(string(raw))
	if err != nil {
		return "", err
	}
	return presignedFileUploadPrefix + base64.RawURLEncoding.EncodeToString([]byte(sealed)), nil
}

func openPresignedFileUploadToken(token string) (*presignedFileUploadToken, error) {
	trimmed := strings.TrimSpace(token)
	if !strings.HasPrefix(trimmed, presignedFileUploadPrefix) {
		return nil, fmt.Errorf("无效的预签名上传凭证")
	}
	rawSealed, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(trimmed, presignedFileUploadPrefix))
	if err != nil {
		return nil, fmt.Errorf("预签名上传凭证编码损坏")
	}
	plain, err := crypto.DecryptSecret(string(rawSealed))
	if err != nil {
		return nil, fmt.Errorf("预签名上传凭证校验失败")
	}
	var p presignedFileUploadToken
	if err := json.Unmarshal([]byte(plain), &p); err != nil {
		return nil, fmt.Errorf("预签名上传凭证格式错误")
	}
	if p.AppID <= 0 || p.FilePath == "" || p.UploadID == "" {
		return nil, fmt.Errorf("预签名上传凭证内容不完整")
	}
	if p.ExpiresUnix < time.Now().Unix() {
		return nil, fmt.Errorf("预签名上传链接已过期，请重新申请")
	}
	return &p, nil
}

// resolveHubPublicURL 解析面向外部浏览器/客户端的 Hub 公网基地址（供 presign 生成直传与公开直链）。
// 优先级设计：避免容器内网调用 FNDECK_DATA_URL（如 http://10.7.122.184:18000）或编排中的内网占位地址污染浏览器公网直链：
//   1. 显式公网环境变量（FNDECK_PUBLIC_URL / FNDECK_HUB_PUBLIC_URL）且 Host 非私网/回环 IP；
//   2. 系统管理后台热配置的公网默认域名（sysconfig.DefaultDomain()，非 fn.local.test 且非私网/回环 IP）；
//   3. 当前请求头（X-Forwarded-Host / Host）且非私网/回环 IP；
//   4. 纯内网兜底：显式环境变量 > 当前请求 Host > sysconfig.PublicScheme() + "://" + sysconfig.DefaultDomain()。
func resolveHubPublicURL(req *http.Request) string {
	var fallbackEnv string
	for _, key := range []string{"FNDECK_PUBLIC_URL", "FNDECK_HUB_PUBLIC_URL"} {
		if v := strings.TrimRight(strings.TrimSpace(os.Getenv(key)), "/"); v != "" {
			if fallbackEnv == "" {
				fallbackEnv = v
			}
			if !isPrivateOrLocalURL(v) {
				return v
			}
		}
	}

	if dom := strings.TrimSpace(sysconfig.DefaultDomain()); dom != "" &&
		!strings.EqualFold(dom, "fn.local.test") &&
		!isPrivateOrLocalHost(dom) {
		return strings.TrimRight(sysconfig.PublicScheme()+"://"+dom, "/")
	}

	if reqURL := requestOriginURL(req); reqURL != "" && !isPrivateOrLocalURL(reqURL) {
		return reqURL
	}
	if fallbackEnv != "" {
		return fallbackEnv
	}
	if reqURL := requestOriginURL(req); reqURL != "" {
		return reqURL
	}
	return strings.TrimRight(sysconfig.PublicScheme()+"://"+sysconfig.DefaultDomain(), "/")
}

func requestOriginURL(req *http.Request) string {
	if req == nil {
		return ""
	}
	host := strings.TrimSpace(req.Header.Get("X-Forwarded-Host"))
	if idx := strings.IndexByte(host, ','); idx > 0 {
		host = strings.TrimSpace(host[:idx])
	}
	if host == "" {
		host = strings.TrimSpace(req.Host)
	}
	if host == "" {
		return ""
	}
	scheme := strings.TrimSpace(req.Header.Get("X-Forwarded-Proto"))
	if idx := strings.IndexByte(scheme, ','); idx > 0 {
		scheme = strings.TrimSpace(scheme[:idx])
	}
	if scheme == "" {
		if req.TLS != nil {
			scheme = "https"
		} else if isPrivateOrLocalHost(host) {
			scheme = "http"
		} else {
			scheme = sysconfig.PublicScheme()
		}
	}
	return strings.TrimRight(scheme+"://"+host, "/")
}

func isPrivateOrLocalURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return true
	}
	return isPrivateOrLocalHost(u.Host)
}

func isPrivateOrLocalHost(hostPort string) bool {
	h := strings.TrimSpace(hostPort)
	if h == "" {
		return true
	}
	if parsedHost, _, err := net.SplitHostPort(h); err == nil {
		h = parsedHost
	}
	h = strings.Trim(h, "[]")
	low := strings.ToLower(h)
	if low == "localhost" || strings.HasSuffix(low, ".local") || strings.HasSuffix(low, ".internal") || low == "fn.local.test" {
		return true
	}
	ip := net.ParseIP(h)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return true
	}
	// RFC 6598 运营商级 NAT / 虚拟组网（100.64.0.0/10）同样不可直接给公网浏览器访问
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
		return true
	}
	return false
}

func encodeFileURLPath(cleanPath string) string {
	parts := strings.Split(cleanPath, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	return strings.Join(parts, "/")
}

// readFileUploadBody 读取云存储直传或分片请求体（兼容原始二进制流与 multipart/form-data），
// 按动态上限（平台单文件上限或套餐剩余空间）硬截断读流，防止恶意或误操作大包打满内存或超传。
func readFileUploadBody(req *http.Request, limit int64, quotaBounded bool) ([]byte, int, error) {
	if limit <= 0 {
		limit = int64(appstorage.MaxSingleFileBytes)
	}
	tooLargeErr := func() (int, error) {
		if quotaBounded {
			return http.StatusTooManyRequests, fmt.Errorf("上传内容超出当前套餐云存储剩余空间上限（当前可上传上限 %s），请清理旧文件或升级套餐", artifact.FormatUploadBytes(limit))
		}
		return http.StatusRequestEntityTooLarge, fmt.Errorf("上传内容超过允许上限（最大 %s）", artifact.FormatUploadBytes(limit))
	}

	ct := strings.ToLower(strings.TrimSpace(req.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := req.ParseMultipartForm(16 << 20); err != nil {
			return nil, http.StatusBadRequest, fmt.Errorf("解析 multipart 上传请求失败: %w", err)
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
			return nil, http.StatusBadRequest, fmt.Errorf("multipart 表单中未找到上传文件字段")
		}
		f, _, err := req.FormFile(fileHeaderKey)
		if err != nil {
			return nil, http.StatusBadRequest, fmt.Errorf("读取上传文件字段失败: %w", err)
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, limit+1))
		if err != nil {
			return nil, http.StatusBadRequest, fmt.Errorf("读取上传文件内容失败: %w", err)
		}
		if int64(len(raw)) > limit {
			st, lErr := tooLargeErr()
			return nil, st, lErr
		}
		return raw, http.StatusOK, nil
	}

	raw, err := io.ReadAll(io.LimitReader(req.Body, limit+1))
	if err != nil {
		return nil, http.StatusBadRequest, fmt.Errorf("读取请求体失败: %w", err)
	}
	if int64(len(raw)) > limit {
		st, lErr := tooLargeErr()
		return nil, st, lErr
	}
	return raw, http.StatusOK, nil
}
