// Package appstorage 实现面向业务应用的文件云存储（上传、下载、前缀列举、公开直链与短期 HMAC 签名直链）。
// 底层直接复用 artifact.DefaultStore()（兼容 S3 对象存储与本地持久化卷），按 files/app_<id>/ 严格隔离命名空间。
package appstorage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/dao"
	"github.com/ayflying/fndeck/server/internal/model/do"
	"github.com/ayflying/fndeck/server/internal/model/entity"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
	"github.com/ayflying/fndeck/server/internal/service/crypto"
)

const (
	// MaxSingleFileBytes 单次不分片直传硬上限 100MB（防整文件读入内存 OOM；更大文件请走分片上传）。
	MaxSingleFileBytes = 100 * 1024 * 1024
	// MaxS3FallbackChunkedFileBytes S3 小分片（<5MiB）无法走 S3 原生零拷贝时，内存并发直写的安全上限 256MB。
	MaxS3FallbackChunkedFileBytes = 256 * 1024 * 1024
	// MaxMultipartFileBytes S3 原生零拷贝 Multipart 与本地流式分片支持的单文件硬上限 2GB（实际同时受应用套餐云存储剩余空间约束取较小值）。
	MaxMultipartFileBytes int64 = 2 * 1024 * 1024 * 1024
	// DefaultSignTTLSec 临时签名下载链接默认有效期 1 小时。
	DefaultSignTTLSec = 3600
	// MaxSignTTLSec 临时签名下载链接最大有效期 7 天。
	MaxSignTTLSec = 7 * 24 * 3600
)

// FileItemView 返回给前端、REST API 与运行期 SDK 的文件元信息。
type FileItemView struct {
	Id          int64  `json:"id"`
	AppId       int64  `json:"app_id"`
	FilePath    string `json:"file_path"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	SHA256      string `json:"sha256"`
	IsPublic    bool   `json:"is_public"`
	PublicURL   string `json:"public_url,omitempty"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// ListResult 返回文件列表与该应用云存储总占用统计。
type ListResult struct {
	Items      []FileItemView `json:"items"`
	TotalCount int            `json:"total_count"`
	TotalBytes int64          `json:"total_bytes"`
}

// Service 提供应用级云存储读写与签名能力。
type Service struct{}

// New 创建应用云存储服务实例。
func New() *Service {
	return &Service{}
}

// NormalizeFilePath 严格校验并规范化应用内文件相对路径，杜绝目录穿越与非法字符。
func NormalizeFilePath(raw string) (string, error) {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	s = strings.TrimLeft(s, "/")
	if s == "" {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "文件路径不能为空")
	}
	if len(s) > 400 {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "文件路径长度不能超过 400 字符")
	}
	for _, r := range s {
		if r < 32 || r == 127 {
			return "", gerror.NewCode(gcode.CodeValidationFailed, "文件路径包含非法控制字符")
		}
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return "", gerror.NewCode(gcode.CodeValidationFailed, "文件路径包含非法目录穿越段")
		}
	}
	cleaned := path.Clean("/" + s)
	cleaned = strings.TrimLeft(cleaned, "/")
	if cleaned == "" || cleaned == "." || strings.HasPrefix(cleaned, "..") || strings.Contains(cleaned, "/../") {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "文件路径包含非法目录穿越段")
	}
	return cleaned, nil
}

// BuildStorageKey 构造底层对象存储键名，按应用 ID 强隔离。
func BuildStorageKey(appID int64, cleanPath string) string {
	return fmt.Sprintf("files/app_%d/%s", appID, cleanPath)
}

// PutFile 上传或覆盖应用内文件，同时落盘元数据与 SHA-256 摘要。
func (s *Service) PutFile(ctx context.Context, appID int64, rawPath string, data []byte, contentType string, isPublic bool) (*FileItemView, error) {
	if appID <= 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "无效的应用 ID")
	}
	if int64(len(data)) > MaxSingleFileBytes {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "单文件大小超出上限（最大 %d MB）", MaxSingleFileBytes/(1024*1024))
	}
	cleanPath, err := NormalizeFilePath(rawPath)
	if err != nil {
		return nil, err
	}

	ct := strings.TrimSpace(contentType)
	if ct == "" {
		ct = DetectContentType(cleanPath, data)
	}
	sum := sha256.Sum256(data)
	sumHex := hex.EncodeToString(sum[:])
	storageKey := BuildStorageKey(appID, cleanPath)

	if err = artifact.DefaultStore().Put(ctx, storageKey, data); err != nil {
		return nil, gerror.Wrap(err, "写入云存储文件失败")
	}

	return s.upsertFileMeta(ctx, appID, cleanPath, storageKey, ct, int64(len(data)), sumHex, isPublic)
}

// CommitStoredFile 在对象字节已通过 S3 原生分片合并或流式直写落盘至 storageKey 后，
// 直接写入或更新 app_files 元数据，彻底避免再次读取或重写整份大文件字节。
func (s *Service) CommitStoredFile(
	ctx context.Context,
	appID int64,
	rawPath string,
	storageKey string,
	sizeBytes int64,
	sha256Hex string,
	contentType string,
	isPublic bool,
) (*FileItemView, error) {
	if appID <= 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "无效的应用 ID")
	}
	if sizeBytes > MaxMultipartFileBytes {
		return nil, gerror.NewCodef(gcode.CodeValidationFailed, "单文件大小超出上限（最大 %d GB）", MaxMultipartFileBytes/(1024*1024*1024))
	}
	cleanPath, err := NormalizeFilePath(rawPath)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(storageKey) == "" {
		storageKey = BuildStorageKey(appID, cleanPath)
	}
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		ct = DetectContentType(cleanPath, nil)
	}
	return s.upsertFileMeta(ctx, appID, cleanPath, storageKey, ct, sizeBytes, strings.TrimSpace(sha256Hex), isPublic)
}

func (s *Service) upsertFileMeta(
	ctx context.Context,
	appID int64,
	cleanPath string,
	storageKey string,
	ct string,
	sizeBytes int64,
	sumHex string,
	isPublic bool,
) (*FileItemView, error) {
	var existing *entity.AppFiles
	_ = dao.AppFiles.Ctx(ctx).Where(do.AppFiles{
		AppId:    appID,
		FilePath: cleanPath,
	}).Scan(&existing)

	var err error
	if existing == nil {
		_, err = dao.AppFiles.Ctx(ctx).Data(do.AppFiles{
			AppId:       appID,
			FilePath:    cleanPath,
			StorageKey:  storageKey,
			ContentType: ct,
			SizeBytes:   sizeBytes,
			Sha256:      sumHex,
			IsPublic:    isPublic,
		}).Insert()
	} else {
		_, err = dao.AppFiles.Ctx(ctx).Where(do.AppFiles{Id: existing.Id}).Data(do.AppFiles{
			StorageKey:  storageKey,
			ContentType: ct,
			SizeBytes:   sizeBytes,
			Sha256:      sumHex,
			IsPublic:    isPublic,
		}).Update()
	}
	if err != nil {
		return nil, gerror.Wrap(err, "保存云存储文件元数据失败")
	}

	var rec *entity.AppFiles
	if err = dao.AppFiles.Ctx(ctx).Where(do.AppFiles{AppId: appID, FilePath: cleanPath}).Scan(&rec); err != nil || rec == nil {
		return nil, gerror.Wrap(err, "回读云存储文件元数据失败")
	}
	v := toFileView(rec)
	return &v, nil
}

// GetFileMeta 仅读取文件元数据（不拉取文件字节）。
func (s *Service) GetFileMeta(ctx context.Context, appID int64, rawPath string) (*entity.AppFiles, error) {
	cleanPath, err := NormalizeFilePath(rawPath)
	if err != nil {
		return nil, err
	}
	var rec *entity.AppFiles
	if err = dao.AppFiles.Ctx(ctx).Where(do.AppFiles{AppId: appID, FilePath: cleanPath}).Scan(&rec); err != nil {
		return nil, gerror.Wrap(err, "查询文件元数据失败")
	}
	if rec == nil {
		return nil, gerror.NewCode(gcode.CodeNotFound, "目标文件不存在")
	}
	return rec, nil
}

// GetFile 读取应用内指定文件的元数据与二进制内容。
func (s *Service) GetFile(ctx context.Context, appID int64, rawPath string) (*entity.AppFiles, []byte, error) {
	rec, err := s.GetFileMeta(ctx, appID, rawPath)
	if err != nil {
		return nil, nil, err
	}
	data, err := artifact.DefaultStore().Get(ctx, rec.StorageKey)
	if err != nil {
		return nil, nil, gerror.Wrap(err, "读取云存储文件内容失败")
	}
	return rec, data, nil
}

// OpenFileStream 打开应用云存储文件的流式读取句柄（支持 HTTP Range，零整文件内存缓冲）。
func (s *Service) OpenFileStream(ctx context.Context, appID int64, rawPath, rangeHeader string) (*entity.AppFiles, *artifact.ObjectStream, error) {
	rec, err := s.GetFileMeta(ctx, appID, rawPath)
	if err != nil {
		return nil, nil, err
	}
	st := artifact.DefaultStore()
	if streamSt, ok := st.(artifact.StreamReadStore); ok {
		stream, sErr := streamSt.OpenStream(ctx, rec.StorageKey, rangeHeader)
		if sErr != nil {
			return nil, nil, gerror.Wrap(sErr, "流式读取云存储文件内容失败")
		}
		return rec, stream, nil
	}
	data, err := st.Get(ctx, rec.StorageKey)
	if err != nil {
		return nil, nil, gerror.Wrap(err, "读取云存储文件内容失败")
	}
	return rec, &artifact.ObjectStream{
		Body:          io.NopCloser(bytes.NewReader(data)),
		ContentLength: int64(len(data)),
		StatusCode:    http.StatusOK,
	}, nil
}

// ReadTextFile 读取 UTF-8 文本文件内容及元数据；二进制内容不会被错误转换为字符串。
func (s *Service) ReadTextFile(ctx context.Context, appID int64, rawPath string) (*FileItemView, string, error) {
	rec, data, err := s.GetFile(ctx, appID, rawPath)
	if err != nil {
		return nil, "", err
	}
	if !utf8.Valid(data) {
		return nil, "", gerror.NewCode(gcode.CodeValidationFailed, "目标文件不是有效的 UTF-8 文本文件")
	}
	v := toFileView(rec)
	return &v, string(data), nil
}

// SaveTextFile 保存 UTF-8 文本文件，支持覆盖已有文件或写入新文件。
func (s *Service) SaveTextFile(ctx context.Context, appID int64, rawPath, content, contentType string, isPublic bool) (*FileItemView, error) {
	if !utf8.ValidString(content) {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "文件内容不是有效的 UTF-8 文本")
	}
	return s.PutFile(ctx, appID, rawPath, []byte(content), contentType, isPublic)
}

// CreateTextFile 创建空的 UTF-8 文本文件；目标已存在时返回冲突错误。
func (s *Service) CreateTextFile(ctx context.Context, appID int64, rawPath, contentType string, isPublic bool) (*FileItemView, error) {
	if _, err := s.GetFileMeta(ctx, appID, rawPath); err == nil {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "目标文件已存在")
	} else if gerror.Code(err) != gcode.CodeNotFound {
		return nil, err
	}
	return s.SaveTextFile(ctx, appID, rawPath, "", contentType, isPublic)
}

// RenameFile 在同一应用命名空间内移动文件并同步元数据。
func (s *Service) RenameFile(ctx context.Context, appID int64, rawPath, newRawPath string) (*FileItemView, error) {
	oldPath, err := NormalizeFilePath(rawPath)
	if err != nil {
		return nil, err
	}
	newPath, err := NormalizeFilePath(newRawPath)
	if err != nil {
		return nil, err
	}
	if oldPath == newPath {
		return s.GetFileMetaView(ctx, appID, oldPath)
	}
	rec, data, err := s.GetFile(ctx, appID, oldPath)
	if err != nil {
		return nil, err
	}
	if _, err = s.GetFileMeta(ctx, appID, newPath); err == nil {
		return nil, gerror.NewCode(gcode.CodeBusinessValidationFailed, "目标文件已存在")
	} else if gerror.Code(err) != gcode.CodeNotFound {
		return nil, err
	}
	newKey := BuildStorageKey(appID, newPath)
	if err = artifact.DefaultStore().Put(ctx, newKey, data); err != nil {
		return nil, gerror.Wrap(err, "写入重命名后的文件失败")
	}
	if _, err = dao.AppFiles.Ctx(ctx).Where(do.AppFiles{Id: rec.Id}).Data(do.AppFiles{FilePath: newPath, StorageKey: newKey}).Update(); err != nil {
		_ = artifact.DefaultStore().Delete(ctx, newKey)
		return nil, gerror.Wrap(err, "更新重命名文件元数据失败")
	}
	_ = artifact.DefaultStore().Delete(ctx, rec.StorageKey)
	return s.GetFileMetaView(ctx, appID, newPath)
}

func (s *Service) GetFileMetaView(ctx context.Context, appID int64, cleanPath string) (*FileItemView, error) {
	rec, err := s.GetFileMeta(ctx, appID, cleanPath)
	if err != nil {
		return nil, err
	}
	v := toFileView(rec)
	return &v, nil
}

// ListFiles 按前缀列举应用内文件并统计总占用字节数。
func (s *Service) ListFiles(ctx context.Context, appID int64, prefix string, limit int) (*ListResult, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	cols := dao.AppFiles.Columns()
	m := dao.AppFiles.Ctx(ctx).Where(do.AppFiles{AppId: appID})
	p := strings.TrimLeft(strings.TrimSpace(strings.ReplaceAll(prefix, "\\", "/")), "/")
	if p != "" {
		m = m.WhereLike(cols.FilePath, p+"%")
	}

	var rows []*entity.AppFiles
	if err := m.OrderAsc(cols.FilePath).Limit(limit).Scan(&rows); err != nil {
		return nil, gerror.Wrap(err, "列举云存储文件失败")
	}
	items := make([]FileItemView, 0, len(rows))
	var totalBytes int64
	for _, r := range rows {
		items = append(items, toFileView(r))
		totalBytes += r.SizeBytes
	}
	return &ListResult{
		Items:      items,
		TotalCount: len(items),
		TotalBytes: totalBytes,
	}, nil
}

// SetPublic 切换指定文件的公开直链访问开关。
func (s *Service) SetPublic(ctx context.Context, appID int64, rawPath string, isPublic bool) (*FileItemView, error) {
	rec, err := s.GetFileMeta(ctx, appID, rawPath)
	if err != nil {
		return nil, err
	}
	if _, err = dao.AppFiles.Ctx(ctx).Where(do.AppFiles{Id: rec.Id}).Data(do.AppFiles{
		IsPublic: isPublic,
	}).Update(); err != nil {
		return nil, gerror.Wrap(err, "更新文件公开状态失败")
	}
	rec.IsPublic = isPublic
	v := toFileView(rec)
	return &v, nil
}

// DeleteFile 删除应用内单个文件（软删元数据并清理底层存储对象）。
func (s *Service) DeleteFile(ctx context.Context, appID int64, rawPath string) error {
	rec, err := s.GetFileMeta(ctx, appID, rawPath)
	if err != nil {
		return err
	}
	if _, err = dao.AppFiles.Ctx(ctx).Where(do.AppFiles{Id: rec.Id}).Delete(); err != nil {
		return gerror.Wrap(err, "删除云存储文件元数据失败")
	}
	_ = artifact.DefaultStore().Delete(ctx, rec.StorageKey)
	return nil
}

// PurgeAppFiles 在销毁应用且 keep_data=false 时彻底清理该应用的全部云存储对象与元数据。
func (s *Service) PurgeAppFiles(ctx context.Context, appID int64) error {
	var rows []*entity.AppFiles
	if err := dao.AppFiles.Ctx(ctx).Where(do.AppFiles{AppId: appID}).Scan(&rows); err != nil {
		return err
	}
	for _, r := range rows {
		_ = artifact.DefaultStore().Delete(ctx, r.StorageKey)
	}
	_, err := dao.AppFiles.Ctx(ctx).Where(do.AppFiles{AppId: appID}).Delete()
	return err
}

// SignFilePath 为应用内文件签发短期免鉴权直链路径（支持私有文件临时授权下载/展示）。
func (s *Service) SignFilePath(appID int64, cleanPath string, ttlSec int) (signedPath string, expiresUnix int64) {
	if ttlSec <= 0 {
		ttlSec = DefaultSignTTLSec
	}
	if ttlSec > MaxSignTTLSec {
		ttlSec = MaxSignTTLSec
	}
	expiresUnix = time.Now().Add(time.Duration(ttlSec) * time.Second).Unix()
	sig := computeFileSig(appID, cleanPath, expiresUnix)
	signedPath = fmt.Sprintf("/files/%d/%s?expires=%d&sig=%s", appID, encodeURLPath(cleanPath), expiresUnix, sig)
	return signedPath, expiresUnix
}

// VerifyFileSignature 校验公开直链上的短期 HMAC 签名与有效期。
func VerifyFileSignature(appID int64, cleanPath string, expiresUnix int64, sig string) bool {
	if appID <= 0 || cleanPath == "" || expiresUnix <= time.Now().Unix() || sig == "" {
		return false
	}
	expected := computeFileSig(appID, cleanPath, expiresUnix)
	return hmac.Equal([]byte(expected), []byte(sig))
}

func computeFileSig(appID int64, cleanPath string, expiresUnix int64) string {
	secret := strings.TrimSpace(os.Getenv("FNDECK_MASTER_KEY"))
	if secret == "" {
		secret = crypto.ProcessFallbackSecret()
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("file:" + strconv.FormatInt(appID, 10) + ":" + cleanPath + ":" + strconv.FormatInt(expiresUnix, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

// DetectContentType 根据文件扩展名和前 512 字节内容推断标准 MIME 类型。
func DetectContentType(filePath string, data []byte) string {
	if ext := strings.ToLower(filepath.Ext(filePath)); ext != "" {
		if byExt := mime.TypeByExtension(ext); byExt != "" {
			return byExt
		}
		switch ext {
		case ".ts", ".tsx", ".mjs":
			return "application/javascript; charset=utf-8"
		case ".webp":
			return "image/webp"
		case ".svg":
			return "image/svg+xml"
		case ".woff2":
			return "font/woff2"
		}
	}
	if len(data) > 0 {
		return http.DetectContentType(data)
	}
	return "application/octet-stream"
}

func encodeURLPath(cleanPath string) string {
	parts := strings.Split(cleanPath, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

func toFileView(r *entity.AppFiles) FileItemView {
	v := FileItemView{
		Id:          r.Id,
		AppId:       r.AppId,
		FilePath:    r.FilePath,
		ContentType: r.ContentType,
		SizeBytes:   r.SizeBytes,
		SHA256:      r.Sha256,
		IsPublic:    r.IsPublic,
	}
	if r.IsPublic {
		v.PublicURL = fmt.Sprintf("/files/%d/%s", r.AppId, encodeURLPath(r.FilePath))
	}
	if r.CreatedAt != nil {
		v.CreatedAt = r.CreatedAt.Format("Y-m-d H:i:s")
	}
	if r.UpdatedAt != nil {
		v.UpdatedAt = r.UpdatedAt.Format("Y-m-d H:i:s")
	}
	return v
}
