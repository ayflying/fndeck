package artifact

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
)

// s3Store 基于纯 Go 标准库实现 AWS Signature V4 S3 兼容客户端（零外部 SDK 依赖），
// 支持 MinIO、RustFS、Cloudflare R2、七牛 Kodo S3 与阿里云 OSS 等。
type s3Store struct {
	endpoint  string
	bucket    string
	region    string
	accessKey string
	secretKey string
	prefix    string
	pathStyle bool
	client    *http.Client
}

// S3Config 描述系统管理中可动态热更新的 S3 兼容对象存储配置。
type S3Config struct {
	Enabled   bool   `json:"enabled"`
	Endpoint  string `json:"endpoint"`
	Bucket    string `json:"bucket"`
	Region    string `json:"region"`
	Prefix    string `json:"prefix"`
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key"`
	PathStyle bool   `json:"path_style"`
}

// NewS3StoreFromConfig 根据显式配置创建 S3 存储客户端（供系统管理热更新与连通性测试复用）。
func NewS3StoreFromConfig(cfg S3Config) (Store, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	bucket := strings.TrimSpace(cfg.Bucket)
	accessKey := strings.TrimSpace(cfg.AccessKey)
	secretKey := strings.TrimSpace(cfg.SecretKey)
	if endpoint == "" || bucket == "" || accessKey == "" || secretKey == "" {
		return nil, gerror.New("启用 S3 存储需填写 Endpoint、Bucket、AccessKey 与 SecretKey")
	}
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		endpoint = "http://" + endpoint
	}
	if _, err := url.Parse(endpoint); err != nil {
		return nil, gerror.Wrap(err, "S3 Endpoint 格式不合法")
	}
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = "us-east-1"
	}
	prefix := strings.Trim(strings.TrimSpace(cfg.Prefix), "/")
	if prefix == "" {
		prefix = "artifacts"
	}
	return &s3Store{
		endpoint:  endpoint,
		bucket:    bucket,
		region:    region,
		accessKey: accessKey,
		secretKey: secretKey,
		prefix:    prefix,
		pathStyle: cfg.PathStyle,
		client:    &http.Client{Timeout: 30 * time.Second},
	}, nil
}

// TestS3Connection 真实探测 S3 桶读写连通性（写入探针对象并读回校验，验证签名与权限可用）。
func TestS3Connection(ctx context.Context, cfg S3Config) error {
	st, err := NewS3StoreFromConfig(cfg)
	if err != nil {
		return err
	}
	probeKey := "_fndeck_probe/health.txt"
	probeData := []byte("fndeck-s3-ok")
	if err = st.Put(ctx, probeKey, probeData); err != nil {
		return err
	}
	got, err := st.Get(ctx, probeKey)
	if err != nil {
		return err
	}
	if string(got) != string(probeData) {
		return gerror.New("S3 读回内容校验不一致")
	}
	return nil
}

func newS3StoreFromEnv() (Store, bool, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(os.Getenv("FNDECK_S3_ENDPOINT")), "/")
	bucket := strings.TrimSpace(os.Getenv("FNDECK_S3_BUCKET"))
	accessKey := strings.TrimSpace(os.Getenv("FNDECK_S3_ACCESS_KEY"))
	secretKey := strings.TrimSpace(os.Getenv("FNDECK_S3_SECRET_KEY"))
	if endpoint == "" && bucket == "" {
		return nil, false, nil
	}
	st, err := NewS3StoreFromConfig(S3Config{
		Enabled:   true,
		Endpoint:  endpoint,
		Bucket:    bucket,
		Region:    os.Getenv("FNDECK_S3_REGION"),
		Prefix:    os.Getenv("FNDECK_S3_PREFIX"),
		AccessKey: accessKey,
		SecretKey: secretKey,
		PathStyle: !strings.EqualFold(strings.TrimSpace(os.Getenv("FNDECK_S3_PATH_STYLE")), "false"),
	})
	if err != nil {
		return nil, false, err
	}
	return st, true, nil
}

func (s *s3Store) Backend() string {
	return BackendS3
}

func (s *s3Store) objectKey(relPath string) string {
	clean := strings.TrimLeft(relPath, "/")
	if s.prefix == "" {
		return clean
	}
	return s.prefix + "/" + clean
}

func (s *s3Store) objectURL(key string) (targetURL, canonicalURI string, err error) {
	u, err := url.Parse(s.endpoint)
	if err != nil {
		return "", "", err
	}
	encKey := encodeS3Path(key)
	if s.pathStyle {
		canonicalURI = "/" + url.PathEscape(s.bucket)
		if encKey != "" {
			canonicalURI += "/" + encKey
		}
		u.Path = canonicalURI
		return u.Scheme + "://" + u.Host + canonicalURI, canonicalURI, nil
	}
	u.Host = s.bucket + "." + u.Host
	canonicalURI = "/" + encKey
	return u.Scheme + "://" + u.Host + canonicalURI, canonicalURI, nil
}

func (s *s3Store) Put(ctx context.Context, relPath string, data []byte) error {
	key := s.objectKey(relPath)
	status, body, err := s.doSignedRequest(ctx, http.MethodPut, key, data, "application/gzip")
	if err != nil {
		return err
	}
	// 首次使用 MinIO/RustFS 若桶尚未创建，自动建桶后重试一次
	if status == http.StatusNotFound && strings.Contains(string(body), "NoSuchBucket") {
		if bErr := s.ensureBucket(ctx); bErr != nil {
			return bErr
		}
		status, body, err = s.doSignedRequest(ctx, http.MethodPut, key, data, "application/gzip")
		if err != nil {
			return err
		}
	}
	if status < 200 || status >= 300 {
		return gerror.Newf("上传代码包到 S3 失败（HTTP %d）: %s", status, truncateStr(string(body), 300))
	}
	return nil
}

func (s *s3Store) Get(ctx context.Context, relPath string) ([]byte, error) {
	key := s.objectKey(relPath)
	status, body, err := s.doSignedRequest(ctx, http.MethodGet, key, nil, "")
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, gerror.Newf("从 S3 读取对象失败（HTTP %d）: %s", status, truncateStr(string(body), 300))
	}
	return body, nil
}

func (s *s3Store) Delete(ctx context.Context, relPath string) error {
	key := s.objectKey(relPath)
	status, body, err := s.doSignedRequest(ctx, http.MethodDelete, key, nil, "")
	if err != nil {
		return err
	}
	if status == http.StatusNotFound || (status >= 200 && status < 300) {
		return nil
	}
	return gerror.Newf("从 S3 删除对象失败（HTTP %d）: %s", status, truncateStr(string(body), 300))
}

func (s *s3Store) ensureBucket(ctx context.Context) error {
	status, body, err := s.doSignedRequest(ctx, http.MethodPut, "", nil, "")
	if err != nil {
		return gerror.Wrap(err, "自动创建 S3 Bucket 失败")
	}
	// 200 创建成功或 409 BucketAlreadyOwnedByYou 均视为就绪
	if status == http.StatusOK || status == http.StatusConflict {
		return nil
	}
	return gerror.Newf("自动创建 S3 Bucket(%s) 失败（HTTP %d）: %s", s.bucket, status, truncateStr(string(body), 300))
}

func (s *s3Store) doSignedRequest(ctx context.Context, method, key string, payload []byte, contentType string) (int, []byte, error) {
	targetURL, canonicalURI, err := s.objectURL(key)
	if err != nil {
		return 0, nil, err
	}
	var bodyReader io.Reader
	if payload != nil {
		bodyReader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if payload != nil {
		req.ContentLength = int64(len(payload))
	}

	s.signV4(req, canonicalURI, payload, time.Now().UTC())

	resp, err := s.client.Do(req)
	if err != nil {
		return 0, nil, gerror.Wrap(err, "请求 S3 兼容接口失败")
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 128*1024*1024))
	if err != nil {
		return resp.StatusCode, nil, gerror.Wrap(err, "读取 S3 响应失败")
	}
	return resp.StatusCode, respBody, nil
}

// signV4 按 AWS Signature Version 4 规范计算 Authorization 请求头。
func (s *s3Store) signV4(req *http.Request, canonicalURI string, payload []byte, now time.Time) {
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadHash := sha256Hex(payload)

	req.Header.Set("Host", req.URL.Host)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	headersToSign := map[string]string{
		"host":                 req.URL.Host,
		"x-amz-content-sha256": payloadHash,
		"x-amz-date":           amzDate,
	}
	keys := make([]string, 0, len(headersToSign))
	for k := range headersToSign {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var canonHeaders strings.Builder
	for _, k := range keys {
		canonHeaders.WriteString(k)
		canonHeaders.WriteByte(':')
		canonHeaders.WriteString(strings.TrimSpace(headersToSign[k]))
		canonHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(keys, ";")

	canonicalRequest := strings.Join([]string{
		req.Method,
		canonicalURI,
		"",
		canonHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	credentialScope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, s.region)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		credentialScope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+s.secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, s.region)
	kService := hmacSHA256(kRegion, "s3")
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	authHeader := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		s.accessKey, credentialScope, signedHeaders, signature)
	req.Header.Set("Authorization", authHeader)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

func encodeS3Path(key string) string {
	if key == "" {
		return ""
	}
	segs := strings.Split(key, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return strings.Join(segs, "/")
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
