package artifact

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/gogf/gf/v2/frame/g"
)

const (
	// BackendLocal 表示代码包存储在 Hub 本地挂载卷（默认单机模式）。
	BackendLocal = "local"
	// BackendS3 表示代码包存储在 S3 兼容对象存储（MinIO / RustFS / R2 / OSS，支持多副本 Hub 共享）。
	BackendS3 = "s3"
)

// S3CompletedPart 描述 S3 原生分片上传中单个已完成分片的序号与 ETag。
type S3CompletedPart struct {
	PartNumber int    `json:"part"`
	ETag       string `json:"etag"`
}

// MultipartStore 表示底层存储原生支持 S3 风格零拷贝分片上传与服务端合并。
type MultipartStore interface {
	InitiateMultipartUpload(ctx context.Context, relPath, contentType string) (s3UploadID string, err error)
	UploadPart(ctx context.Context, relPath, s3UploadID string, partNumber int, data []byte) (etag string, err error)
	CompleteMultipartUpload(ctx context.Context, relPath, s3UploadID string, parts []S3CompletedPart) error
	AbortMultipartUpload(ctx context.Context, relPath, s3UploadID string) error
}

// ObjectStream 表示零整文件内存缓冲的对象流式读取句柄（支持 HTTP Range 断点续传与音视频拖动）。
type ObjectStream struct {
	Body          io.ReadCloser
	ContentLength int64
	ContentRange  string
	AcceptRanges  string
	StatusCode    int
}

// StreamReadStore 表示底层存储支持流式按 Range 读取大对象，避免将数百 MB/GB 文件一次性读入 Hub 内存。
type StreamReadStore interface {
	OpenStream(ctx context.Context, relPath, rangeHeader string) (*ObjectStream, error)
}

// StreamAssembleStore 表示底层存储支持不经过大块内存缓冲的本地流式分片拼接与原子落盘。
type StreamAssembleStore interface {
	AssemblePartsTo(ctx context.Context, partRelPaths []string, destRelPath string, maxBytes int64) (sizeBytes int64, sha256Hex string, err error)
}

// StatStore 表示底层存储支持零流量查询对象的真实字节大小（如 S3 HeadObject / 本地 os.Stat）。
type StatStore interface {
	Stat(ctx context.Context, relPath string) (sizeBytes int64, err error)
}

// StatObjectSize 查询底层存储中指定对象的真实字节大小（零文件体流量，不支持 StatStore 时返回 -1, nil）。
func StatObjectSize(ctx context.Context, relPath string) (int64, error) {
	st, ok := DefaultStore().(StatStore)
	if !ok {
		return -1, nil
	}
	return st.Stat(ctx, relPath)
}

// Store 抽象代码包、应用云存储与静态站点对象的统一存储后端，解耦本地目录与对象存储。
type Store interface {
	Backend() string
	Put(ctx context.Context, relPath string, data []byte) error
	Get(ctx context.Context, relPath string) ([]byte, error)
	Delete(ctx context.Context, relPath string) error
}

type localStore struct {
	baseDir string
}

func newLocalStore(baseDir string) Store {
	return &localStore{baseDir: baseDir}
}

func (l *localStore) Backend() string {
	return BackendLocal
}

func (l *localStore) Put(_ context.Context, relPath string, data []byte) error {
	fullPath := filepath.Join(l.baseDir, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return gerror.Wrap(err, "创建代码包存储目录失败")
	}
	if err := os.WriteFile(fullPath, data, 0o644); err != nil {
		return gerror.Wrap(err, "写入代码包文件失败")
	}
	return nil
}

func (l *localStore) Get(_ context.Context, relPath string) ([]byte, error) {
	fullPath := filepath.Join(l.baseDir, filepath.FromSlash(relPath))
	data, err := os.ReadFile(fullPath)
	if err != nil {
		return nil, gerror.Wrap(err, "读取代码包文件失败")
	}
	return data, nil
}

func (l *localStore) Stat(_ context.Context, relPath string) (int64, error) {
	fullPath := filepath.Join(l.baseDir, filepath.FromSlash(relPath))
	info, err := os.Stat(fullPath)
	if err != nil {
		return 0, gerror.Wrap(err, "查询本地存储对象大小失败")
	}
	return info.Size(), nil
}

func (l *localStore) Delete(_ context.Context, relPath string) error {
	fullPath := filepath.Join(l.baseDir, filepath.FromSlash(relPath))
	if err := os.Remove(fullPath); err != nil && !os.IsNotExist(err) {
		return gerror.Wrap(err, "删除本地存储文件失败")
	}
	// 顺手清理变空的父级版本目录，避免历史版本清理后留下大量空文件夹（绝不删除 baseDir 本身）
	baseClean := filepath.Clean(l.baseDir)
	for dir := filepath.Dir(fullPath); dir != baseClean && dir != "." && dir != string(filepath.Separator); dir = filepath.Dir(dir) {
		if !strings.HasPrefix(dir, baseClean+string(filepath.Separator)) {
			break
		}
		if err := os.Remove(dir); err != nil {
			break
		}
	}
	return nil
}

// AssemblePartsTo 在本地磁盘上以流式拷贝直接拼接分片并原子重命名至最终目标路径，避免大文件占满内存或二次读写。
func (l *localStore) AssemblePartsTo(ctx context.Context, partRelPaths []string, destRelPath string, maxBytes int64) (int64, string, error) {
	destFull := filepath.Join(l.baseDir, filepath.FromSlash(destRelPath))
	if err := os.MkdirAll(filepath.Dir(destFull), 0o755); err != nil {
		return 0, "", gerror.Wrap(err, "创建目标存储目录失败")
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(destFull), ".assemble-*")
	if err != nil {
		return 0, "", gerror.Wrap(err, "创建流式合并临时文件失败")
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	mw := io.MultiWriter(tmpFile, hasher)
	var total int64
	for idx, rel := range partRelPaths {
		if ctx != nil && ctx.Err() != nil {
			return 0, "", ctx.Err()
		}
		pFull := filepath.Join(l.baseDir, filepath.FromSlash(rel))
		pf, openErr := os.Open(pFull)
		if openErr != nil {
			return 0, "", gerror.NewCodef(gcode.CodeValidationFailed, "缺少第 %d/%d 个上传分片，请补传该分片后重试合并", idx+1, len(partRelPaths))
		}
		n, copyErr := io.Copy(mw, pf)
		_ = pf.Close()
		if copyErr != nil {
			return 0, "", gerror.Wrapf(copyErr, "流式合并第 %d 个分片失败", idx+1)
		}
		total += n
		if maxBytes > 0 && total > maxBytes {
			return 0, "", gerror.NewCodef(gcode.CodeValidationFailed, "分片合并后总体积超过上限（最大 %d MB）", maxBytes/(1024*1024))
		}
	}
	if err := tmpFile.Close(); err != nil {
		return 0, "", gerror.Wrap(err, "落盘关闭合并文件失败")
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return 0, "", gerror.Wrap(err, "设置合并文件权限失败")
	}
	if err := os.Rename(tmpPath, destFull); err != nil {
		return 0, "", gerror.Wrap(err, "原子切换最终文件失败")
	}
	cleanupTmp = false
	return total, hex.EncodeToString(hasher.Sum(nil)), nil
}

// OpenStream 以零内存缓冲方式打开本地对象流，原生支持单个 HTTP Range 字节范围请求（206 Partial Content）。
func (l *localStore) OpenStream(_ context.Context, relPath, rangeHeader string) (*ObjectStream, error) {
	fullPath := filepath.Join(l.baseDir, filepath.FromSlash(relPath))
	f, err := os.Open(fullPath)
	if err != nil {
		return nil, gerror.Wrap(err, "打开本地存储文件失败")
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, gerror.Wrap(err, "读取本地存储文件信息失败")
	}
	total := info.Size()
	if start, end, ok := parseSingleByteRange(rangeHeader, total); ok {
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			_ = f.Close()
			return nil, gerror.Wrap(err, "定位文件 Range 偏移失败")
		}
		length := end - start + 1
		return &ObjectStream{
			Body:          &limitedReadCloser{r: io.LimitReader(f, length), c: f},
			ContentLength: length,
			ContentRange:  "bytes " + strconv.FormatInt(start, 10) + "-" + strconv.FormatInt(end, 10) + "/" + strconv.FormatInt(total, 10),
			AcceptRanges:  "bytes",
			StatusCode:    http.StatusPartialContent,
		}, nil
	}
	return &ObjectStream{
		Body:          f,
		ContentLength: total,
		AcceptRanges:  "bytes",
		StatusCode:    http.StatusOK,
	}, nil
}

type limitedReadCloser struct {
	r io.Reader
	c io.Closer
}

func (l *limitedReadCloser) Read(p []byte) (int, error) { return l.r.Read(p) }
func (l *limitedReadCloser) Close() error               { return l.c.Close() }

// parseSingleByteRange 解析标准单个 HTTP Range 头（bytes=start-end / bytes=start- / bytes=-suffix）。
func parseSingleByteRange(raw string, total int64) (start, end int64, ok bool) {
	raw = strings.TrimSpace(raw)
	if total <= 0 || !strings.HasPrefix(strings.ToLower(raw), "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(raw[len("bytes="):])
	if spec == "" || strings.Contains(spec, ",") {
		return 0, 0, false
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	sStr, eStr := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if sStr == "" {
		suffix, err := strconv.ParseInt(eStr, 10, 64)
		if err != nil || suffix <= 0 {
			return 0, 0, false
		}
		if suffix > total {
			suffix = total
		}
		return total - suffix, total - 1, true
	}
	s, err := strconv.ParseInt(sStr, 10, 64)
	if err != nil || s < 0 || s >= total {
		return 0, 0, false
	}
	if eStr == "" {
		return s, total - 1, true
	}
	e, err := strconv.ParseInt(eStr, 10, 64)
	if err != nil || e < s {
		return 0, 0, false
	}
	if e >= total {
		e = total - 1
	}
	return s, e, true
}

var (
	defaultStoreMu sync.RWMutex
	defaultStore   Store
)

// DefaultStore 按环境变量返回代码包存储后端：
// 配置完整 FNDECK_S3_* 时使用 S3/MinIO 共享对象存储，否则回落至本地 FNDECK_ARTIFACT_DIR。
func DefaultStore() Store {
	defaultStoreMu.RLock()
	if defaultStore != nil {
		st := defaultStore
		defaultStoreMu.RUnlock()
		return st
	}
	defaultStoreMu.RUnlock()

	defaultStoreMu.Lock()
	defer defaultStoreMu.Unlock()
	if defaultStore != nil {
		return defaultStore
	}

	if s3Store, ok, err := newS3StoreFromEnv(); err != nil {
		g.Log().Warningf(context.Background(), "初始化 S3 代码包存储失败（%v），已降级为本地目录存储", err)
	} else if ok {
		g.Log().Infof(context.Background(), "fndeck 代码包存储已启用 S3 兼容对象存储后端")
		defaultStore = s3Store
		return defaultStore
	}

	dir := strings.TrimSpace(os.Getenv("FNDECK_ARTIFACT_DIR"))
	if dir == "" {
		dir = filepath.Join("data", "artifacts")
	}
	defaultStore = newLocalStore(dir)
	return defaultStore
}

// ApplyDynamicS3Config 支持系统管理后台热切换代码包存储后端（启用 S3 或切回本地目录），无需重启 Hub。
func ApplyDynamicS3Config(cfg S3Config) error {
	defaultStoreMu.Lock()
	defer defaultStoreMu.Unlock()
	if !cfg.Enabled {
		dir := strings.TrimSpace(os.Getenv("FNDECK_ARTIFACT_DIR"))
		if dir == "" {
			dir = filepath.Join("data", "artifacts")
		}
		defaultStore = newLocalStore(dir)
		return nil
	}
	st, err := NewS3StoreFromConfig(cfg)
	if err != nil {
		return err
	}
	defaultStore = st
	return nil
}

// ResetDefaultStore 重置全局存储单例（供单元测试切换环境变量时调用）。
func ResetDefaultStore() {
	defaultStoreMu.Lock()
	defaultStore = nil
	defaultStoreMu.Unlock()
}
