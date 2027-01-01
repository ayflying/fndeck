package artifact

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
)

// s3Store 基于纯 Go 标准库实现 AWS Signature V4 S3 兼容客户端（零外部 SDK 依赖），
// 支持 MinIO、RustFS、Cloudflare R2、七牛 Kodo S3 与阿里云 OSS 等。
type s3Store struct {
	endpoint     string
	bucket       string
	region       string
	accessKey    string
	secretKey    string
	prefix       string
	pathStyle    bool
	client       *http.Client
	streamClient *http.Client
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
		client:    &http.Client{Timeout: 120 * time.Second},
		// 流式下载不限制总耗时（兼容 GB 级大文件慢速下载），仅设置响应头超时防止建连假死
		streamClient: &http.Client{
			Transport: &http.Transport{
				ResponseHeaderTimeout: 30 * time.Second,
			},
		},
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
	status, body, _, err := s.doSignedRequestWithQuery(ctx, http.MethodPut, key, nil, data, "application/octet-stream")
	if err != nil {
		return err
	}
	// 首次使用 MinIO/RustFS 若桶尚未创建，自动建桶后重试一次
	if status == http.StatusNotFound && strings.Contains(string(body), "NoSuchBucket") {
		if bErr := s.ensureBucket(ctx); bErr != nil {
			return bErr
		}
		status, body, _, err = s.doSignedRequestWithQuery(ctx, http.MethodPut, key, nil, data, "application/octet-stream")
		if err != nil {
			return err
		}
	}
	if status < 200 || status >= 300 {
		return gerror.Newf("上传对象到 S3 失败（HTTP %d）: %s", status, truncateStr(string(body), 300))
	}
	return nil
}

func (s *s3Store) Get(ctx context.Context, relPath string) ([]byte, error) {
	key := s.objectKey(relPath)
	status, body, _, err := s.doSignedRequestWithQuery(ctx, http.MethodGet, key, nil, nil, "")
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, gerror.Newf("从 S3 读取对象失败（HTTP %d）: %s", status, truncateStr(string(body), 300))
	}
	return body, nil
}

// Stat 调用 S3 HeadObject 零流量获取目标对象的真实字节大小，供分片合并后强校验配额与落库真实体积。
func (s *s3Store) Stat(ctx context.Context, relPath string) (int64, error) {
	key := s.objectKey(relPath)
	status, body, headers, err := s.doSignedRequestWithQuery(ctx, http.MethodHead, key, nil, nil, "")
	if err != nil {
		return 0, err
	}
	if status < 200 || status >= 300 {
		return 0, gerror.Newf("查询 S3 对象元数据失败（HTTP %d）: %s", status, truncateStr(string(body), 300))
	}
	clStr := strings.TrimSpace(headers.Get("Content-Length"))
	if clStr == "" {
		return 0, gerror.New("S3 HeadObject 响应缺少 Content-Length 头")
	}
	sizeBytes, parseErr := strconv.ParseInt(clStr, 10, 64)
	if parseErr != nil || sizeBytes < 0 {
		return 0, gerror.Newf("S3 HeadObject 返回无效的 Content-Length: %q", clStr)
	}
	return sizeBytes, nil
}

// OpenStream 直接向 S3 发起带可选 Range 头的流式 GET 请求，零内存缓冲透传大对象至客户端（支持 HTTP 206）。
func (s *s3Store) OpenStream(ctx context.Context, relPath, rangeHeader string) (*ObjectStream, error) {
	key := s.objectKey(relPath)
	targetURL, canonicalURI, err := s.objectURL(key)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	if rh := strings.TrimSpace(rangeHeader); rh != "" {
		req.Header.Set("Range", rh)
	}
	s.signV4(req, canonicalURI, "", nil, time.Now().UTC())

	cli := s.streamClient
	if cli == nil {
		cli = &http.Client{}
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, gerror.Wrap(err, "流式请求 S3 对象失败")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, gerror.Newf("从 S3 流式读取对象失败（HTTP %d）: %s", resp.StatusCode, truncateStr(string(errBody), 300))
	}
	return &ObjectStream{
		Body:          resp.Body,
		ContentLength: resp.ContentLength,
		ContentRange:  resp.Header.Get("Content-Range"),
		AcceptRanges:  resp.Header.Get("Accept-Ranges"),
		StatusCode:    resp.StatusCode,
	}, nil
}

func (s *s3Store) Delete(ctx context.Context, relPath string) error {
	key := s.objectKey(relPath)
	status, body, _, err := s.doSignedRequestWithQuery(ctx, http.MethodDelete, key, nil, nil, "")
	if err != nil {
		return err
	}
	if status == http.StatusNotFound || (status >= 200 && status < 300) {
		return nil
	}
	return gerror.Newf("从 S3 删除对象失败（HTTP %d）: %s", status, truncateStr(string(body), 300))
}

// InitiateMultipartUpload 调用 S3 原生 CreateMultipartUpload（POST /{key}?uploads=）在存储端开启零拷贝分片上传会话。
func (s *s3Store) InitiateMultipartUpload(ctx context.Context, relPath, contentType string) (string, error) {
	key := s.objectKey(relPath)
	query := url.Values{"uploads": []string{""}}
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		ct = "application/octet-stream"
	}
	status, body, _, err := s.doSignedRequestWithQuery(ctx, http.MethodPost, key, query, nil, ct)
	if err != nil {
		return "", err
	}
	if status == http.StatusNotFound && strings.Contains(string(body), "NoSuchBucket") {
		if bErr := s.ensureBucket(ctx); bErr != nil {
			return "", bErr
		}
		status, body, _, err = s.doSignedRequestWithQuery(ctx, http.MethodPost, key, query, nil, ct)
		if err != nil {
			return "", err
		}
	}
	if status < 200 || status >= 300 {
		return "", gerror.Newf("初始化 S3 原生分片上传失败（HTTP %d）: %s", status, truncateStr(string(body), 300))
	}
	var res struct {
		UploadId string `xml:"UploadId"`
	}
	if err := xml.Unmarshal(body, &res); err != nil || strings.TrimSpace(res.UploadId) == "" {
		return "", gerror.Newf("解析 S3 CreateMultipartUpload 响应失败: %s", truncateStr(string(body), 300))
	}
	return strings.TrimSpace(res.UploadId), nil
}

// UploadPart 调用 S3 原生 UploadPart（PUT /{key}?partNumber=N&uploadId=X）直传单个分片并返回对象存储 ETag。
func (s *s3Store) UploadPart(ctx context.Context, relPath, s3UploadID string, partNumber int, data []byte) (string, error) {
	key := s.objectKey(relPath)
	query := url.Values{
		"partNumber": []string{strconv.Itoa(partNumber)},
		"uploadId":   []string{s3UploadID},
	}
	status, body, headers, err := s.doSignedRequestWithQuery(ctx, http.MethodPut, key, query, data, "application/octet-stream")
	if err != nil {
		return "", err
	}
	if status < 200 || status >= 300 {
		return "", gerror.Newf("上传 S3 分片 %d 失败（HTTP %d）: %s", partNumber, status, truncateStr(string(body), 300))
	}
	etag := strings.TrimSpace(headers.Get("ETag"))
	if etag == "" {
		etag = `"` + sha256Hex(data)[:32] + `"`
	}
	return etag, nil
}

// CompleteMultipartUpload 调用 S3 原生 CompleteMultipartUpload（POST /{key}?uploadId=X），由对象存储服务端零拷贝合并所有分片。
func (s *s3Store) CompleteMultipartUpload(ctx context.Context, relPath, s3UploadID string, parts []S3CompletedPart) error {
	key := s.objectKey(relPath)
	query := url.Values{"uploadId": []string{s3UploadID}}

	sorted := append([]S3CompletedPart(nil), parts...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].PartNumber < sorted[j].PartNumber })

	type xmlPart struct {
		PartNumber int    `xml:"PartNumber"`
		ETag       string `xml:"ETag"`
	}
	type xmlComplete struct {
		XMLName xml.Name  `xml:"CompleteMultipartUpload"`
		Parts   []xmlPart `xml:"Part"`
	}
	reqXML := xmlComplete{Parts: make([]xmlPart, 0, len(sorted))}
	for _, p := range sorted {
		etag := strings.TrimSpace(p.ETag)
		if etag != "" && !strings.HasPrefix(etag, `"`) {
			etag = `"` + etag + `"`
		}
		reqXML.Parts = append(reqXML.Parts, xmlPart{PartNumber: p.PartNumber, ETag: etag})
	}
	payload, err := xml.Marshal(reqXML)
	if err != nil {
		return gerror.Wrap(err, "序列化 S3 CompleteMultipartUpload XML 失败")
	}

	status, body, _, err := s.doSignedRequestWithQuery(ctx, http.MethodPost, key, query, payload, "application/xml")
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return gerror.Newf("合并 S3 原生分片失败（HTTP %d）: %s", status, truncateStr(string(body), 300))
	}
	// 部分 S3 兼容实现在 200 响应体中返回 XML <Error>，需二次检测
	if strings.Contains(string(body), "<Error>") && !strings.Contains(string(body), "<CompleteMultipartUploadResult") {
		return gerror.Newf("S3 原生分片合并返回错误: %s", truncateStr(string(body), 300))
	}
	return nil
}

// AbortMultipartUpload 调用 S3 原生 AbortMultipartUpload（DELETE /{key}?uploadId=X）取消未完成分片并回收对象存储空间。
func (s *s3Store) AbortMultipartUpload(ctx context.Context, relPath, s3UploadID string) error {
	key := s.objectKey(relPath)
	query := url.Values{"uploadId": []string{s3UploadID}}
	status, body, _, err := s.doSignedRequestWithQuery(ctx, http.MethodDelete, key, query, nil, "")
	if err != nil {
		return err
	}
	if status == http.StatusNotFound || (status >= 200 && status < 300) {
		return nil
	}
	return gerror.Newf("取消 S3 原生分片上传失败（HTTP %d）: %s", status, truncateStr(string(body), 300))
}

func (s *s3Store) ensureBucket(ctx context.Context) error {
	status, body, _, err := s.doSignedRequestWithQuery(ctx, http.MethodPut, "", nil, nil, "")
	if err != nil {
		return gerror.Wrap(err, "自动创建 S3 Bucket 失败")
	}
	// 200 创建成功或 409 BucketAlreadyOwnedByYou 均视为就绪
	if status == http.StatusOK || status == http.StatusConflict {
		return nil
	}
	return gerror.Newf("自动创建 S3 Bucket(%s) 失败（HTTP %d）: %s", s.bucket, status, truncateStr(string(body), 300))
}

func (s *s3Store) doSignedRequestWithQuery(ctx context.Context, method, key string, query url.Values, payload []byte, contentType string) (int, []byte, http.Header, error) {
	targetURL, canonicalURI, err := s.objectURL(key)
	if err != nil {
		return 0, nil, nil, err
	}
	canonicalQuery := buildCanonicalQuery(query)
	if canonicalQuery != "" {
		targetURL += "?" + canonicalQuery
	}
	var bodyReader io.Reader
	if payload != nil {
		bodyReader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return 0, nil, nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if payload != nil {
		req.ContentLength = int64(len(payload))
	}

	s.signV4(req, canonicalURI, canonicalQuery, payload, time.Now().UTC())

	resp, err := s.client.Do(req)
	if err != nil {
		return 0, nil, nil, gerror.Wrap(err, "请求 S3 兼容接口失败")
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 128*1024*1024))
	if err != nil {
		return resp.StatusCode, nil, resp.Header, gerror.Wrap(err, "读取 S3 响应失败")
	}
	return resp.StatusCode, respBody, resp.Header, nil
}

// signV4 按 AWS Signature Version 4 规范计算 Authorization 请求头（支持规范化查询参数签名）。
func (s *s3Store) signV4(req *http.Request, canonicalURI, canonicalQuery string, payload []byte, now time.Time) {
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
		canonicalQuery,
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
		segs[i] = awsPercentEncode(seg)
	}
	return strings.Join(segs, "/")
}

// buildCanonicalQuery 按 AWS SigV4 规范生成排序且 RFC3986 编码的规范化查询字符串（如 uploads=、partNumber=1&uploadId=...）。
func buildCanonicalQuery(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	pairs := make([]string, 0, len(q))
	for k, vals := range q {
		ek := awsPercentEncode(k)
		if len(vals) == 0 {
			pairs = append(pairs, ek+"=")
			continue
		}
		for _, v := range vals {
			pairs = append(pairs, ek+"="+awsPercentEncode(v))
		}
	}
	sort.Strings(pairs)
	return strings.Join(pairs, "&")
}

// awsPercentEncode 按 AWS SigV4（RFC 3986）规则转义字符，空格编码为 %20 而非 +。
func awsPercentEncode(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			b.WriteString(fmt.Sprintf("%%%02X", c))
		}
	}
	return b.String()
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
