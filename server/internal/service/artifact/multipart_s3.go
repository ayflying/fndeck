package artifact

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/service/crypto"
)

const (
	// S3NativeUploadPrefix 标识走底层对象存储原生 Multipart Upload 零拷贝协议的加密上传票据。
	S3NativeUploadPrefix = "s3m_"
	// S3MinMultipartPartBytes S3 协议规定的非末片最小分片体积（5 MiB）。
	S3MinMultipartPartBytes = 5 << 20
)

type s3NativeMultipartPayload struct {
	AppID         int64  `json:"a"`
	StorageKey    string `json:"k"`
	S3UploadID    string `json:"u"`
	ContentType   string `json:"c,omitempty"`
	IsPublic      bool   `json:"p,omitempty"`
	FilePath      string `json:"f,omitempty"`
	MaxTotalBytes int64  `json:"x,omitempty"`
	ExpiresUnix   int64  `json:"e"`
}

// IsS3NativeUploadID 判断上传凭证是否采用底层 S3 原生零拷贝 Multipart 模式。
func IsS3NativeUploadID(uploadID string) bool {
	return strings.HasPrefix(strings.TrimSpace(uploadID), S3NativeUploadPrefix)
}

// SupportsS3NativeMultipart 判断当前生效存储后端是否原生支持 S3 零拷贝分片合并。
func SupportsS3NativeMultipart() bool {
	_, ok := DefaultStore().(MultipartStore)
	return ok
}

// S3NativeUploadTicket 描述已初始化的 S3 原生分片上传票据（AES-256-GCM 自包含加密，天然兼容多副本 Hub 无需落库）。
type S3NativeUploadTicket struct {
	UploadID   string
	StorageKey string
	ExpiresAt  time.Time
}

// InitS3NativeMultipart 直接在 S3 兼容存储中对最终 storageKey 开启原生 Multipart 会话，
// 后续每个分片直通写入 S3，完成时由 S3 服务端零拷贝合并，0 字节回传 Hub。
func InitS3NativeMultipart(ctx context.Context, appID int64, filePath, storageKey, contentType string, isPublic bool, ttl time.Duration) (*S3NativeUploadTicket, error) {
	return InitS3NativeMultipartWithLimit(ctx, appID, filePath, storageKey, contentType, isPublic, 0, ttl)
}

// InitS3NativeMultipartWithLimit 初始化 S3 原生 Multipart 会话，并将本次允许上传的最大字节数签入票据，
// 配合分片累计预算追踪与合并后 HeadObject 实测拦截超传。
func InitS3NativeMultipartWithLimit(ctx context.Context, appID int64, filePath, storageKey, contentType string, isPublic bool, maxTotalBytes int64, ttl time.Duration) (*S3NativeUploadTicket, error) {
	if appID <= 0 || strings.TrimSpace(storageKey) == "" {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "初始化 S3 原生分片上传参数无效")
	}
	ms, ok := DefaultStore().(MultipartStore)
	if !ok {
		return nil, gerror.NewCode(gcode.CodeNotSupported, "当前存储后端不支持 S3 原生分片上传")
	}
	if ttl <= 0 {
		ttl = DefaultUploadTTL
	}
	s3UID, err := ms.InitiateMultipartUpload(ctx, storageKey, contentType)
	if err != nil {
		return nil, err
	}
	exp := time.Now().Add(ttl).UTC().Truncate(time.Second)
	rawJSON, err := json.Marshal(s3NativeMultipartPayload{
		AppID:         appID,
		StorageKey:    storageKey,
		S3UploadID:    s3UID,
		ContentType:   strings.TrimSpace(contentType),
		IsPublic:      isPublic,
		FilePath:      strings.TrimSpace(filePath),
		MaxTotalBytes: maxTotalBytes,
		ExpiresUnix:   exp.Unix(),
	})
	if err != nil {
		return nil, gerror.Wrap(err, "编码 S3 分片票据失败")
	}
	sealed, err := crypto.EncryptSecret(string(rawJSON))
	if err != nil {
		_ = ms.AbortMultipartUpload(ctx, storageKey, s3UID)
		return nil, gerror.Wrap(err, "加密 S3 分片票据失败")
	}
	token := S3NativeUploadPrefix + base64.RawURLEncoding.EncodeToString([]byte(sealed))
	return &S3NativeUploadTicket{
		UploadID:   token,
		StorageKey: storageKey,
		ExpiresAt:  exp,
	}, nil
}

func decodeS3NativeMultipartToken(appID int64, uploadID string) (*s3NativeMultipartPayload, error) {
	trimmed := strings.TrimSpace(uploadID)
	if !strings.HasPrefix(trimmed, S3NativeUploadPrefix) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "无效的 S3 原生分片上传凭证")
	}
	rawSealed, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(trimmed, S3NativeUploadPrefix))
	if err != nil {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "S3 分片上传凭证编码损坏")
	}
	plain, err := crypto.DecryptSecret(string(rawSealed))
	if err != nil {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "S3 分片上传凭证解密或签名校验失败")
	}
	var p s3NativeMultipartPayload
	if err := json.Unmarshal([]byte(plain), &p); err != nil {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "S3 分片上传凭证载荷无效")
	}
	if p.AppID <= 0 || (appID > 0 && p.AppID != appID) {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "S3 分片上传凭证与目标应用不匹配")
	}
	if p.ExpiresUnix < time.Now().Unix() {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "S3 分片上传凭证已过期，请重新初始化上传")
	}
	if strings.TrimSpace(p.StorageKey) == "" || strings.TrimSpace(p.S3UploadID) == "" {
		return nil, gerror.NewCode(gcode.CodeNotAuthorized, "S3 分片上传凭证缺少存储会话信息")
	}
	return &p, nil
}

// InspectS3NativeMultipart 解析并返回 S3 原生分片票据绑定信息（用于预签名直传与落库校验）。
func InspectS3NativeMultipart(appID int64, uploadID string) (filePath, storageKey, contentType string, isPublic bool, resolvedAppID int64, err error) {
	p, decErr := decodeS3NativeMultipartToken(appID, uploadID)
	if decErr != nil {
		return "", "", "", false, 0, decErr
	}
	return p.FilePath, p.StorageKey, p.ContentType, p.IsPublic, p.AppID, nil
}

// InspectS3NativeMultipartMaxBytes 读取 S3 原生分片票据签发时记录的单文件上限（0 表示未在票据中绑定）。
func InspectS3NativeMultipartMaxBytes(appID int64, uploadID string) (int64, error) {
	p, decErr := decodeS3NativeMultipartToken(appID, uploadID)
	if decErr != nil {
		return 0, decErr
	}
	return p.MaxTotalBytes, nil
}

// UploadS3NativePart 将单个分片直接透传到 S3 原生 UploadPart，返回存储端真实 ETag。
func UploadS3NativePart(ctx context.Context, appID int64, uploadID string, part int, raw []byte) (*UploadPartReceipt, error) {
	p, err := decodeS3NativeMultipartToken(appID, uploadID)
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
	ms, ok := DefaultStore().(MultipartStore)
	if !ok {
		return nil, gerror.NewCode(gcode.CodeNotSupported, "当前存储后端不支持 S3 原生分片上传")
	}
	etag, err := ms.UploadPart(ctx, p.StorageKey, p.S3UploadID, part, raw)
	if err != nil {
		return nil, err
	}
	return &UploadPartReceipt{
		UploadID:  strings.TrimSpace(uploadID),
		Target:    UploadTargetFile,
		Part:      part,
		ETag:      etag,
		SizeBytes: int64(len(raw)),
		SHA256:    sha256Hex(raw),
	}, nil
}

// CompleteS3NativeMultipart 直接在对象存储服务端触发零拷贝分片合并（0 字节回传 Hub）。
func CompleteS3NativeMultipart(ctx context.Context, appID int64, uploadID string, parts []S3CompletedPart) (storageKey string, err error) {
	p, err := decodeS3NativeMultipartToken(appID, uploadID)
	if err != nil {
		return "", err
	}
	if len(parts) == 0 || len(parts) > MaxUploadParts {
		return "", gerror.NewCodef(gcode.CodeValidationFailed, "S3 原生分片合并必须提供 1~%d 个分片的 part 与 etag 列表", MaxUploadParts)
	}
	ms, ok := DefaultStore().(MultipartStore)
	if !ok {
		return "", gerror.NewCode(gcode.CodeNotSupported, "当前存储后端不支持 S3 原生分片合并")
	}
	if err := ms.CompleteMultipartUpload(ctx, p.StorageKey, p.S3UploadID, parts); err != nil {
		return "", err
	}
	return p.StorageKey, nil
}

// AbortS3NativeMultipart 主动取消未完成的 S3 原生分片会话并释放对象存储碎片。
func AbortS3NativeMultipart(ctx context.Context, appID int64, uploadID string) error {
	ClearUploadPartTracker(ctx, uploadID)
	p, err := decodeS3NativeMultipartToken(appID, uploadID)
	if err != nil {
		return err
	}
	ms, ok := DefaultStore().(MultipartStore)
	if !ok {
		return nil
	}
	return ms.AbortMultipartUpload(ctx, p.StorageKey, p.S3UploadID)
}
