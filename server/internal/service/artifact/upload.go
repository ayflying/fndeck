package artifact

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/service/crypto"
)

const (
	// UploadTargetCode 表示待上传归档用于热加载代码轨道（deploy_code）。
	UploadTargetCode = "code"
	// UploadTargetStatic 表示待上传归档用于前端静态网页托管（deploy_static）。
	UploadTargetStatic = "static"
	// UploadTargetFile 表示单个普通大文件（云存储/静态托管文件）分片直传，不做压缩包格式限制。
	UploadTargetFile = "file"

	// DefaultUploadTTL 默认一次性上传凭证有效期（10 分钟）。
	DefaultUploadTTL = 10 * time.Minute
	// MaxUploadArchiveBytes 单次直传或分片合并后的压缩包体积上限（64MB，与节点侧拉包上限对齐）。
	MaxUploadArchiveBytes = 64 << 20
	// MaxUploadPartBytes 单个分片体积上限（16MB，既支持 512KB~4MB 穿透反代，也原生兼容 S3 5MB~10MB 标准分片）。
	MaxUploadPartBytes = 16 << 20
	// RecommendedUploadChunkBytes 推荐默认小分片大小（512KB），天然穿透默认 1MB 反代请求体限制。
	RecommendedUploadChunkBytes = 512 << 10
	// MaxUploadParts 单次分片上传允许的最大分片数（1000 片，覆盖最大 2GB 单文件分片直传）。
	MaxUploadParts = 1000
	// chunkFetchConcurrency 合并普通分片时并发拉取与异步清理的协程数上限，避免 40+ 分片串行 RTT 拖慢合并。
	chunkFetchConcurrency = 8
	// MaxExtractFileCount 压缩包解压后允许的最大文件数（防压缩炸弹）。
	MaxExtractFileCount = 2000
	// MaxExtractTotalBytes 压缩包解压后允许的最大总字节数（100MB）。
	MaxExtractTotalBytes = 100 << 20
)

// UploadTicket 描述一次短效打包上传凭证（无状态 HMAC 自包含签名，天然兼容多副本 Hub 集群）。
type UploadTicket struct {
	UploadID  string    // 自包含签名标识：upl_<hex>.<expires>.<sig>
	AppID     int64     // 绑定的目标应用 ID（严禁跨应用消费）
	Target    string    // 目标类型：code 或 static
	RelPath   string    // 制品存储内的临时对象路径
	ExpiresAt time.Time // 凭证过期时间
}

// UploadReceipt 描述归档上传（整包直传或分片合并）成功后的校验回执。
type UploadReceipt struct {
	UploadID   string `json:"upload_id"`
	Target     string `json:"target"`
	Format     string `json:"format"`
	SizeBytes  int64  `json:"size_bytes"`
	SHA256     string `json:"sha256"`
	TotalParts int    `json:"total_parts,omitempty"`
}

// UploadPartReceipt 描述单个分片上传成功后的回执（附带 S3 风格 ETag）。
type UploadPartReceipt struct {
	UploadID  string `json:"upload_id"`
	Target    string `json:"target"`
	Part      int    `json:"part"`
	ETag      string `json:"etag,omitempty"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
}

// NormalizeUploadTarget 校验并归一化上传目标类型（支持 code / static / file）。
func NormalizeUploadTarget(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case UploadTargetCode:
		return UploadTargetCode, nil
	case UploadTargetStatic:
		return UploadTargetStatic, nil
	case UploadTargetFile:
		return UploadTargetFile, nil
	default:
		return "", gerror.NewCode(gcode.CodeValidationFailed, "target 仅支持 code（后端代码）、static（前端静态包）或 file（普通大文件）")
	}
}

// IssueUploadTicket 为指定应用签发短效一次性归档上传凭证（无需落库，支持多副本任意节点校验）。
func IssueUploadTicket(appID int64, target string, ttl time.Duration) (*UploadTicket, error) {
	if appID <= 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "无效的应用 ID")
	}
	normTarget, err := NormalizeUploadTarget(target)
	if err != nil {
		return nil, err
	}
	if ttl <= 0 {
		ttl = DefaultUploadTTL
	}
	randBytes := make([]byte, 12)
	if _, err = rand.Read(randBytes); err != nil {
		return nil, gerror.Wrap(err, "生成上传凭证随机标识失败")
	}
	idPart := "upl_" + hex.EncodeToString(randBytes)
	expiresAt := time.Now().Add(ttl).UTC().Truncate(time.Second)
	expiresUnix := expiresAt.Unix()
	sig := computeUploadHMAC(appID, normTarget, idPart, expiresUnix)

	uploadID := fmt.Sprintf("%s.%d.%s", idPart, expiresUnix, sig)
	return &UploadTicket{
		UploadID:  uploadID,
		AppID:     appID,
		Target:    normTarget,
		RelPath:   buildUploadRelPath(appID, normTarget, idPart),
		ExpiresAt: expiresAt,
	}, nil
}

// VerifyUploadID 严格校验 upload_id 的格式、有效期、应用归属与目标类型，防止跨应用越权或目录穿越。
func VerifyUploadID(appID int64, target, uploadID string) (string, error) {
	if appID <= 0 {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "无效的应用 ID")
	}
	normTarget, err := NormalizeUploadTarget(target)
	if err != nil {
		return "", err
	}
	parts := strings.Split(strings.TrimSpace(uploadID), ".")
	if len(parts) != 3 {
		return "", gerror.NewCode(gcode.CodeNotAuthorized, "上传凭证 upload_id 格式无效")
	}
	idPart, expRaw, sig := parts[0], parts[1], parts[2]
	if !isValidUploadIDPart(idPart) || sig == "" {
		return "", gerror.NewCode(gcode.CodeNotAuthorized, "上传凭证 upload_id 格式非法")
	}
	expires, err := strconv.ParseInt(expRaw, 10, 64)
	if err != nil || expires < time.Now().Unix() {
		return "", gerror.NewCode(gcode.CodeNotAuthorized, "上传凭证已过期，请重新调用 prepare_deploy_upload 获取新上传链接")
	}
	expected := computeUploadHMAC(appID, normTarget, idPart, expires)
	if !hmac.Equal([]byte(expected), []byte(sig)) {
		return "", gerror.NewCode(gcode.CodeNotAuthorized, "上传凭证签名校验失败（请确认与目标应用及 target 匹配）")
	}
	return buildUploadRelPath(appID, normTarget, idPart), nil
}

// DetectArchiveFormat 通过文件头魔数识别上传压缩包格式（tar.gz 或 zip）。
func DetectArchiveFormat(raw []byte) (string, error) {
	if len(raw) < 4 {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "上传内容过短，请上传有效的 .tar.gz 或 .zip 压缩包")
	}
	if raw[0] == 0x1f && raw[1] == 0x8b {
		return "tar.gz", nil
	}
	if raw[0] == 'P' && raw[1] == 'K' && (raw[2] == 0x03 || raw[2] == 0x05 || raw[2] == 0x07) {
		return "zip", nil
	}
	return "", gerror.NewCode(gcode.CodeValidationFailed, "仅支持 .tar.gz（gzip）或 .zip 压缩包，请勿直接上传未压缩的普通文本文件")
}

// SaveUploadedArchive 校验并保存客户端通过短效上传链接提交的压缩包字节流。
func (s *Service) SaveUploadedArchive(ctx context.Context, appID int64, target, uploadID string, raw []byte) (*UploadReceipt, error) {
	relPath, err := VerifyUploadID(appID, target, uploadID)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "上传压缩包不能为空")
	}
	if int64(len(raw)) > MaxUploadArchiveBytes {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "上传压缩包超过单次上限（最大 %d MB）", MaxUploadArchiveBytes/(1024*1024))
	}
	normTarget, _ := NormalizeUploadTarget(target)
	format := "raw"
	if normTarget != UploadTargetFile {
		var fmtErr error
		format, fmtErr = DetectArchiveFormat(raw)
		if fmtErr != nil {
			return nil, fmtErr
		}
	}
	if err = DefaultStore().Put(ctx, relPath, raw); err != nil {
		return nil, gerror.Wrap(err, "写入临时上传文件失败")
	}
	sum := sha256.Sum256(raw)
	return &UploadReceipt{
		UploadID:  strings.TrimSpace(uploadID),
		Target:    normTarget,
		Format:    format,
		SizeBytes: int64(len(raw)),
		SHA256:    hex.EncodeToString(sum[:]),
	}, nil
}

// SaveUploadPart 保存单个上传分片（分片号从 1 开始，支持任意顺序上传与失败重传幂等覆盖，兼容多副本 Hub 共享存储）。
func (s *Service) SaveUploadPart(ctx context.Context, appID int64, target, uploadID string, part int, raw []byte) (*UploadPartReceipt, error) {
	relPath, err := VerifyUploadID(appID, target, uploadID)
	if err != nil {
		return nil, err
	}
	if part < 1 || part > MaxUploadParts {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "分片序号 part 必须在 1 到 %d 之间", MaxUploadParts)
	}
	if len(raw) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "分片内容不能为空")
	}
	if int64(len(raw)) > MaxUploadPartBytes {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "单个分片超过上限（最大 %d MB）", MaxUploadPartBytes/(1024*1024))
	}
	partPath := buildUploadPartRelPath(relPath, part)
	if err = DefaultStore().Put(ctx, partPath, raw); err != nil {
		return nil, gerror.Wrapf(err, "写入第 %d 个上传分片失败", part)
	}
	sum := sha256.Sum256(raw)
	sumHex := hex.EncodeToString(sum[:])
	normTarget, _ := NormalizeUploadTarget(target)
	return &UploadPartReceipt{
		UploadID:  strings.TrimSpace(uploadID),
		Target:    normTarget,
		Part:      part,
		ETag:      `"` + sumHex[:32] + `"`,
		SizeBytes: int64(len(raw)),
		SHA256:    sumHex,
	}, nil
}

// fetchPartsConcurrently 以有界并发（最多 8 协程）拉取全部分片字节，大幅压低 S3/远程存储多片合并耗时。
func fetchPartsConcurrently(ctx context.Context, store Store, partPaths []string, maxTotalBytes int64) ([][]byte, int64, error) {
	chunks := make([][]byte, len(partPaths))
	sem := make(chan struct{}, chunkFetchConcurrency)
	var (
		wg       sync.WaitGroup
		firstErr error
		errOnce  sync.Once
	)
	for i, pPath := range partPaths {
		i, pPath := i, pPath
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if ctx != nil && ctx.Err() != nil {
				errOnce.Do(func() { firstErr = ctx.Err() })
				return
			}
			data, err := store.Get(ctx, pPath)
			if err != nil {
				errOnce.Do(func() {
					firstErr = gerror.NewCodef(gcode.CodeValidationFailed, "缺少第 %d/%d 个上传分片，请补传该分片后重试合并", i+1, len(partPaths))
				})
				return
			}
			chunks[i] = data
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, 0, firstErr
	}
	var total int64
	for _, c := range chunks {
		total += int64(len(c))
		if maxTotalBytes > 0 && total > maxTotalBytes {
			return nil, 0, gerror.NewCodef(gcode.CodeValidationFailed, "分片合并后总体积超过上限（最大 %d MB）", maxTotalBytes/(1024*1024))
		}
	}
	return chunks, total, nil
}

// cleanupPartsAsync 在合并落盘成功后清理所有临时分片对象：
// - 本地磁盘后端删除耗时仅毫秒级，直接同步完成清理避免测试或目录竞争；
// - S3 等远程对象存储后台 8 并发异步回收，避免 40+ 次远端 DELETE 拖慢合并响应。
func cleanupPartsAsync(store Store, partPaths []string) {
	if store == nil || len(partPaths) == 0 {
		return
	}
	paths := append([]string(nil), partPaths...)
	runCleanup := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		sem := make(chan struct{}, chunkFetchConcurrency)
		var wg sync.WaitGroup
		for _, p := range paths {
			p := p
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				_ = store.Delete(ctx, p)
			}()
		}
		wg.Wait()
	}
	if store.Backend() == BackendLocal {
		runCleanup()
		return
	}
	go runCleanup()
}

// CompleteChunkedUpload 按 1..totalParts 并发拉取校验并合并全部分片为最终临时对象，
// 支持可选整包 SHA-256 核验；合并落盘成功后后台异步并发清理所有分片碎片对象，不阻塞响应。
func (s *Service) CompleteChunkedUpload(ctx context.Context, appID int64, target, uploadID string, totalParts int, expectedSHA256 string) (*UploadReceipt, error) {
	relPath, err := VerifyUploadID(appID, target, uploadID)
	if err != nil {
		return nil, err
	}
	if totalParts < 1 || totalParts > MaxUploadParts {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "总分片数 total_parts 必须在 1 到 %d 之间", MaxUploadParts)
	}

	store := DefaultStore()
	partPaths := make([]string, totalParts)
	for i := 1; i <= totalParts; i++ {
		partPaths[i-1] = buildUploadPartRelPath(relPath, i)
	}

	chunks, totalBytes, err := fetchPartsConcurrently(ctx, store, partPaths, MaxUploadArchiveBytes)
	if err != nil {
		return nil, err
	}
	if totalBytes == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "合并后的文件为空")
	}
	var merged bytes.Buffer
	merged.Grow(int(totalBytes))
	for _, c := range chunks {
		_, _ = merged.Write(c)
	}
	fullRaw := merged.Bytes()
	normTarget, _ := NormalizeUploadTarget(target)
	format := "raw"
	if normTarget != UploadTargetFile {
		var fmtErr error
		format, fmtErr = DetectArchiveFormat(fullRaw)
		if fmtErr != nil {
			return nil, fmtErr
		}
	}
	sum := sha256.Sum256(fullRaw)
	actualSHA := hex.EncodeToString(sum[:])
	if want := strings.ToLower(strings.TrimSpace(expectedSHA256)); want != "" && actualSHA != want {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "合并后 SHA-256 校验不匹配（期望 %s，实际 %s），请检查分片顺序或重传", want, actualSHA)
	}

	if err = store.Put(ctx, relPath, fullRaw); err != nil {
		return nil, gerror.Wrap(err, "写入合并后的文件失败")
	}
	// 合并落盘成功后后台异步并发清理分片碎片，避免 40+ 次串行 DELETE 拖慢接口响应
	cleanupPartsAsync(store, partPaths)

	return &UploadReceipt{
		UploadID:   strings.TrimSpace(uploadID),
		Target:     normTarget,
		Format:     format,
		SizeBytes:  int64(len(fullRaw)),
		SHA256:     actualSHA,
		TotalParts: totalParts,
	}, nil
}

// AssembleFileUploadDirect 直接把 target=file 的分片合并落盘到最终业务存储路径 destStorageKey（如 files/app_<id>/<path>），
// 彻底省去“写入 tmp-uploads → 再次读回 → 再次写入 files/”的多余整包搬运；
// 本地磁盘后端采用零大内存流式拷贝，S3 后端采用 8 并发拉片 + 一次直写 + 后台异步清理分片。
func (s *Service) AssembleFileUploadDirect(
	ctx context.Context,
	appID int64,
	uploadID string,
	totalParts int,
	expectedSHA256 string,
	destStorageKey string,
	maxBytes int64,
) (sizeBytes int64, actualSHA string, err error) {
	relPath, err := VerifyUploadID(appID, UploadTargetFile, uploadID)
	if err != nil {
		return 0, "", err
	}
	if totalParts < 1 || totalParts > MaxUploadParts {
		return 0, "", gerror.NewCodef(gcode.CodeValidationFailed, "总分片数 total_parts 必须在 1 到 %d 之间", MaxUploadParts)
	}
	if strings.TrimSpace(destStorageKey) == "" {
		return 0, "", gerror.NewCode(gcode.CodeValidationFailed, "目标存储路径不能为空")
	}
	if maxBytes <= 0 {
		maxBytes = MaxUploadArchiveBytes
	}

	store := DefaultStore()
	partPaths := make([]string, totalParts)
	for i := 1; i <= totalParts; i++ {
		partPaths[i-1] = buildUploadPartRelPath(relPath, i)
	}

	// 快速路径 1：本地磁盘后端流式拼接 + 原子 rename，不把大文件读进内存
	if streamStore, ok := store.(StreamAssembleStore); ok {
		sz, shaHex, asmErr := streamStore.AssemblePartsTo(ctx, partPaths, destStorageKey, maxBytes)
		if asmErr != nil {
			return 0, "", asmErr
		}
		if sz == 0 {
			_ = store.Delete(ctx, destStorageKey)
			return 0, "", gerror.NewCode(gcode.CodeValidationFailed, "合并后的文件为空")
		}
		if want := strings.ToLower(strings.TrimSpace(expectedSHA256)); want != "" && shaHex != want {
			_ = store.Delete(ctx, destStorageKey)
			return 0, "", gerror.NewCodef(gcode.CodeValidationFailed, "合并后 SHA-256 校验不匹配（期望 %s，实际 %s），请检查分片顺序或重传", want, shaHex)
		}
		cleanupPartsAsync(store, partPaths)
		return sz, shaHex, nil
	}

	// 快速路径 2：S3 等远程对象存储，8 并发拉片并一次性直写最终 destStorageKey（彻底消除 tmp 中转读写）
	chunks, totalBytes, err := fetchPartsConcurrently(ctx, store, partPaths, maxBytes)
	if err != nil {
		return 0, "", err
	}
	if totalBytes == 0 {
		return 0, "", gerror.NewCode(gcode.CodeValidationFailed, "合并后的文件为空")
	}
	var merged bytes.Buffer
	merged.Grow(int(totalBytes))
	for _, c := range chunks {
		_, _ = merged.Write(c)
	}
	fullRaw := merged.Bytes()
	sum := sha256.Sum256(fullRaw)
	shaHex := hex.EncodeToString(sum[:])
	if want := strings.ToLower(strings.TrimSpace(expectedSHA256)); want != "" && shaHex != want {
		return 0, "", gerror.NewCodef(gcode.CodeValidationFailed, "合并后 SHA-256 校验不匹配（期望 %s，实际 %s），请检查分片顺序或重传", want, shaHex)
	}
	if err = store.Put(ctx, destStorageKey, fullRaw); err != nil {
		return 0, "", gerror.Wrap(err, "直写最终云存储对象失败")
	}
	cleanupPartsAsync(store, partPaths)
	return int64(len(fullRaw)), shaHex, nil
}

// AbortChunkedUpload 主动取消未完成的分片上传并异步回收已上传碎片（同时兼容 S3 原生与普通分片）。
func (s *Service) AbortChunkedUpload(ctx context.Context, appID int64, target, uploadID string, maxPartHint int) error {
	ClearUploadPartTracker(ctx, uploadID)
	if IsS3NativeUploadID(uploadID) {
		return AbortS3NativeMultipart(ctx, appID, uploadID)
	}
	relPath, err := VerifyUploadID(appID, target, uploadID)
	if err != nil {
		return err
	}
	limit := maxPartHint
	if limit <= 0 || limit > MaxUploadParts {
		limit = 64
	}
	store := DefaultStore()
	paths := make([]string, 0, limit+1)
	paths = append(paths, relPath)
	for i := 1; i <= limit; i++ {
		paths = append(paths, buildUploadPartRelPath(relPath, i))
	}
	cleanupPartsAsync(store, paths)
	return nil
}

// LoadUploadedArchive 校验 upload_id 并读取先前已上传的压缩包原始字节，同时返回便于发布完成后焚毁的临时路径。
func (s *Service) LoadUploadedArchive(ctx context.Context, appID int64, target, uploadID string) ([]byte, string, error) {
	relPath, err := VerifyUploadID(appID, target, uploadID)
	if err != nil {
		return nil, "", err
	}
	raw, err := DefaultStore().Get(ctx, relPath)
	if err != nil {
		return nil, "", gerror.NewCode(gcode.CodeNotFound, "未找到对应的上传归档，请确认已完成文件上传且未被重复消费")
	}
	return raw, relPath, nil
}

// DeleteUploadedArchive 发布完成后立即清理临时上传归档，避免对象存储或本地磁盘残留垃圾。
func (s *Service) DeleteUploadedArchive(ctx context.Context, relPath string) {
	if strings.TrimSpace(relPath) == "" {
		return
	}
	_ = DefaultStore().Delete(ctx, relPath)
}

// ExtractArchiveFiles 安全解压 .tar.gz 或 .zip 归档为“规范化相对路径 → 原始字节”映射。
// 参数说明：
//   - stripCommonTopDir 为 true 时，若全部有效文件均位于同一个顶层目录（如 dist/ 或 server/）下，自动剥离该层目录；
//   - preservePrefix 非空时（例如用户显式指定 entry="src/index.ts"），若共同顶层目录恰好与 preservePrefix 首段重合则保留该目录，避免破坏入口相对路径。
func ExtractArchiveFiles(raw []byte, stripCommonTopDir bool, preservePrefix string) (map[string][]byte, error) {
	format, err := DetectArchiveFormat(raw)
	if err != nil {
		return nil, err
	}
	var entries map[string][]byte
	switch format {
	case "zip":
		entries, err = extractZipBytes(raw)
	case "tar.gz":
		entries, err = extractTarGzBytes(raw)
	default:
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "不支持的压缩包格式："+format)
	}
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "压缩包中未包含任何有效文件")
	}

	// 可选自动剥离单一包裹顶层目录（如打包 dist/ 或 server/ 时常见的一层外壳目录）
	if stripCommonTopDir {
		paths := make([]string, 0, len(entries))
		for p := range entries {
			paths = append(paths, p)
		}
		if top := detectCommonArchiveTopDir(paths); top != "" && !shouldKeepTopDir(top, preservePrefix) {
			stripped := make(map[string][]byte, len(entries))
			for p, data := range entries {
				rel := strings.TrimPrefix(p, top)
				clean, cErr := sanitizeRelPath(rel)
				if cErr != nil {
					return nil, cErr
				}
				stripped[clean] = data
			}
			entries = stripped
		}
	}
	return entries, nil
}

func extractZipBytes(raw []byte) (map[string][]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "无法解析 zip 压缩包："+err.Error())
	}
	out := make(map[string][]byte, len(zr.File))
	var totalBytes int64
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		// 拒绝符号链接，防止打包恶意软链逃逸
		if f.Mode()&os.ModeSymlink != 0 {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "压缩包禁止包含符号链接："+f.Name)
		}
		normName := strings.TrimLeft(strings.ReplaceAll(f.Name, "\\", "/"), "/")
		if shouldSkipArchiveEntry(normName) {
			continue
		}
		cleanPath, cErr := sanitizeRelPath(normName)
		if cErr != nil {
			return nil, cErr
		}
		if len(out) >= MaxExtractFileCount {
			return nil, gerror.NewCodef(gcode.CodeValidationFailed, "压缩包文件数超过上限（最多 %d 个）", MaxExtractFileCount)
		}
		rc, oErr := f.Open()
		if oErr != nil {
			return nil, gerror.Wrapf(oErr, "读取 zip 内文件 %q 失败", cleanPath)
		}
		data, rErr := io.ReadAll(io.LimitReader(rc, MaxExtractTotalBytes-totalBytes+1))
		_ = rc.Close()
		if rErr != nil {
			return nil, gerror.Wrapf(rErr, "解压 zip 内文件 %q 失败", cleanPath)
		}
		totalBytes += int64(len(data))
		if totalBytes > MaxExtractTotalBytes {
			return nil, gerror.NewCodef(gcode.CodeValidationFailed, "压缩包解压后总体积超过上限（最大 %d MB）", MaxExtractTotalBytes/(1024*1024))
		}
		out[cleanPath] = data
	}
	return out, nil
}

func extractTarGzBytes(raw []byte) (map[string][]byte, error) {
	gzr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "无法解析 gzip 压缩包："+err.Error())
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	out := make(map[string][]byte)
	var totalBytes int64
	for {
		hdr, nextErr := tr.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "解析 tar 归档失败："+nextErr.Error())
		}
		switch hdr.Typeflag {
		case tar.TypeDir, tar.TypeXHeader, tar.TypeXGlobalHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
			continue
		case tar.TypeSymlink, tar.TypeLink:
			return nil, gerror.NewCode(gcode.CodeValidationFailed, "压缩包禁止包含符号链接或硬链接："+hdr.Name)
		case tar.TypeReg, tar.TypeRegA:
		default:
			continue
		}
		normName := strings.TrimLeft(strings.ReplaceAll(hdr.Name, "\\", "/"), "/")
		normName = strings.TrimPrefix(normName, "./")
		if shouldSkipArchiveEntry(normName) {
			continue
		}
		cleanPath, cErr := sanitizeRelPath(normName)
		if cErr != nil {
			return nil, cErr
		}
		if len(out) >= MaxExtractFileCount {
			return nil, gerror.NewCodef(gcode.CodeValidationFailed, "压缩包文件数超过上限（最多 %d 个）", MaxExtractFileCount)
		}
		data, rErr := io.ReadAll(io.LimitReader(tr, MaxExtractTotalBytes-totalBytes+1))
		if rErr != nil {
			return nil, gerror.Wrapf(rErr, "解压 tar 内文件 %q 失败", cleanPath)
		}
		totalBytes += int64(len(data))
		if totalBytes > MaxExtractTotalBytes {
			return nil, gerror.NewCodef(gcode.CodeValidationFailed, "压缩包解压后总体积超过上限（最大 %d MB）", MaxExtractTotalBytes/(1024*1024))
		}
		out[cleanPath] = data
	}
	return out, nil
}

func shouldSkipArchiveEntry(normPath string) bool {
	if normPath == "" || strings.HasSuffix(normPath, "/") {
		return true
	}
	if strings.HasPrefix(normPath, "__MACOSX/") || strings.Contains(normPath, "/__MACOSX/") {
		return true
	}
	base := normPath
	if idx := strings.LastIndexByte(normPath, '/'); idx >= 0 {
		base = normPath[idx+1:]
	}
	return base == ".DS_Store" || strings.HasPrefix(base, "._")
}

func detectCommonArchiveTopDir(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	var top string
	for _, p := range paths {
		idx := strings.IndexByte(p, '/')
		if idx <= 0 {
			return ""
		}
		dir := p[:idx+1]
		if top == "" {
			top = dir
		} else if top != dir {
			return ""
		}
	}
	return top
}

func shouldKeepTopDir(topDir, preservePrefix string) bool {
	p := strings.TrimLeft(strings.ReplaceAll(strings.TrimSpace(preservePrefix), "\\", "/"), "/")
	p = strings.TrimPrefix(p, "./")
	if p == "" {
		return false
	}
	return strings.HasPrefix(p, topDir)
}

func buildUploadRelPath(appID int64, target, idPart string) string {
	return fmt.Sprintf("tmp-uploads/app-%d/%s/%s.pkg", appID, target, idPart)
}

func buildUploadPartRelPath(finalRelPath string, part int) string {
	return fmt.Sprintf("%s.parts/%06d.part", strings.TrimSuffix(finalRelPath, ".pkg"), part)
}

func isValidUploadIDPart(s string) bool {
	if !strings.HasPrefix(s, "upl_") || len(s) < 12 || len(s) > 64 {
		return false
	}
	for i := 4; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func computeUploadHMAC(appID int64, target, idPart string, expires int64) string {
	secret := strings.TrimSpace(os.Getenv("FNDECK_JWT_SECRET"))
	if secret == "" {
		secret = crypto.ProcessFallbackSecret()
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("deploy-upload|"))
	mac.Write([]byte(strconv.FormatInt(appID, 10)))
	mac.Write([]byte("|"))
	mac.Write([]byte(target))
	mac.Write([]byte("|"))
	mac.Write([]byte(idPart))
	mac.Write([]byte("|"))
	mac.Write([]byte(strconv.FormatInt(expires, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}
