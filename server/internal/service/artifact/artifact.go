// Package artifact 负责热加载代码包的打包存储、依赖哈希计算与短期签名下载验证。
// 支持本地持久化卷（单机默认）与 S3 兼容对象存储（MinIO/RustFS/R2/OSS，多副本 Hub 共享）双后端。
package artifact

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gcode"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/service/crypto"
)

// BundleResult 描述打包后的代码包元数据。
type BundleResult struct {
	RelPath   string // 相对 FNDECK_ARTIFACT_DIR 的存储路径
	SHA256    string // 归档内容 SHA-256 摘要
	DepsHash  string // 依赖清单规范化哈希（无依赖时为空）
	EntryFile string // 入口文件路径
}

// Service 提供代码包持久化与签名校验能力（动态委托给全局 DefaultStore，确保系统管理热切换 S3 立即生效）。
type Service struct{}

// New 创建代码包服务。
func New() *Service {
	return &Service{}
}

// Backend 返回当前生效的代码包存储后端类型（s3 或 local）。
func (s *Service) Backend() string {
	return DefaultStore().Backend()
}

// DecodeInlineFileContent 解析内联文件映射（files map[string]string）中的单个文件内容：
// - 普通文本源码直接按 UTF-8 原文存储；
// - 若以 "base64:" 开头，则严格解码为原始字节（兼容二进制资源，同时拒绝空 "base64:" 或非法编码避免写入脏文件）。
func DecodeInlineFileContent(filePath, raw string) ([]byte, error) {
	if !strings.HasPrefix(raw, "base64:") {
		return []byte(raw), nil
	}
	payload := strings.TrimSpace(strings.TrimPrefix(raw, "base64:"))
	if payload == "" {
		return nil, gerror.NewCodef(
			gcode.CodeValidationFailed,
			"文件 %q 的 base64 内容为空，请直接提交文本原文或有效的 base64 编码数据",
			filePath,
		)
	}
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, gerror.WrapCodef(
			gcode.CodeValidationFailed,
			err,
			"解码文件 %q 的 base64 内容失败",
			filePath,
		)
	}
	return decoded, nil
}

// SaveCodeBundle 将 AI/开发者提交的源码文件映射（默认文本原文，兼容 base64: 前缀二进制）与可选依赖清单打包为确定性 tar.gz 归档并落盘。
func (s *Service) SaveCodeBundle(
	appId int64,
	versionNo int,
	runtime string,
	files map[string]string,
	dependencies string,
	entry string,
) (*BundleResult, error) {
	if len(files) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "代码文件映射不能为空")
	}
	rawFiles := make(map[string][]byte, len(files))
	for k, v := range files {
		decoded, err := DecodeInlineFileContent(k, v)
		if err != nil {
			return nil, err
		}
		rawFiles[k] = decoded
	}
	return s.SaveCodeBundleBytes(appId, versionNo, runtime, rawFiles, dependencies, entry)
}

// SaveCodeBundleBytes 将任意字节文件映射（同时兼容文本源码与二进制资源，供内联 JSON 与压缩包直传共用）
// 打包为确定性 tar.gz 归档并落盘；当未显式传 dependencies 时自动识别根目录 package.json / requirements.txt 计算依赖哈希。
func (s *Service) SaveCodeBundleBytes(
	appId int64,
	versionNo int,
	runtime string,
	files map[string][]byte,
	dependencies string,
	entry string,
) (*BundleResult, error) {
	if len(files) == 0 {
		return nil, gerror.NewCode(gcode.CodeValidationFailed, "代码文件映射不能为空")
	}

	// 规范化文件映射，校验路径防止目录穿越（.. 或绝对路径）
	cleanFiles := make(map[string][]byte, len(files)+1)
	for rawPath, content := range files {
		cleanPath, err := sanitizeRelPath(rawPath)
		if err != nil {
			return nil, err
		}
		cleanFiles[cleanPath] = content
	}

	// 处理可选依赖清单并计算规范化依赖哈希（同依赖清单命中节点缓存）；
	// 若未显式传 dependencies 但归档根目录已包含 package.json / requirements.txt，自动纳入依赖哈希。
	depsFileName := "requirements.txt"
	if runtime == "node" || runtime == "bun" {
		depsFileName = "package.json"
	}
	depsTrimmed := strings.TrimSpace(dependencies)
	depsHash := ""
	if depsTrimmed != "" {
		cleanFiles[depsFileName] = []byte(depsTrimmed + "\n")
		depsHash = ComputeDepsHash(runtime, depsTrimmed)
	} else if existingDeps, ok := cleanFiles[depsFileName]; ok && len(bytes.TrimSpace(existingDeps)) > 0 {
		depsHash = ComputeDepsHash(runtime, string(existingDeps))
	}

	entryFile := strings.TrimSpace(entry)
	if entryFile == "" {
		switch runtime {
		case "bun":
			entryFile = "index.ts"
			if _, ok := cleanFiles["index.ts"]; !ok {
				if _, ok := cleanFiles["index.mjs"]; ok {
					entryFile = "index.mjs"
				} else if _, ok := cleanFiles["index.js"]; ok {
					entryFile = "index.js"
				}
			}
		case "node":
			entryFile = "index.js"
			if _, ok := cleanFiles["index.mjs"]; ok {
				entryFile = "index.mjs"
			} else if _, ok := cleanFiles["index.ts"]; ok {
				entryFile = "index.ts"
			}
		default:
			entryFile = "main.py"
		}
	} else {
		var err error
		entryFile, err = sanitizeRelPath(entryFile)
		if err != nil {
			return nil, gerror.Wrap(err, "入口文件路径不合法")
		}
	}

	// 按路径排序写出确定性 tar.gz（固定时间戳，保证相同源码产生相同 SHA-256）
	keys := make([]string, 0, len(cleanFiles))
	for k := range cleanFiles {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	fixedTime := time.Unix(0, 0).UTC()

	for _, name := range keys {
		data := cleanFiles[name]
		hdr := &tar.Header{
			Name:    name,
			Mode:    0o644,
			Size:    int64(len(data)),
			ModTime: fixedTime,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, gerror.Wrap(err, "写入代码包归档头失败")
		}
		if _, err := tw.Write(data); err != nil {
			return nil, gerror.Wrap(err, "写入代码包归档内容失败")
		}
	}
	if err := tw.Close(); err != nil {
		return nil, gerror.Wrap(err, "封包 tar 失败")
	}
	if err := gzw.Close(); err != nil {
		return nil, gerror.Wrap(err, "压缩 gzip 失败")
	}

	archiveBytes := buf.Bytes()
	sum := sha256.Sum256(archiveBytes)
	shaHex := hex.EncodeToString(sum[:])

	relPath := filepath.ToSlash(filepath.Join(fmt.Sprintf("app-%d", appId), fmt.Sprintf("v%d-%s.tar.gz", versionNo, shaHex[:12])))
	if err := DefaultStore().Put(context.Background(), relPath, archiveBytes); err != nil {
		return nil, err
	}

	return &BundleResult{
		RelPath:   relPath,
		SHA256:    shaHex,
		DepsHash:  depsHash,
		EntryFile: entryFile,
	}, nil
}

// ReadBundle 按相对路径安全读取已落盘的代码包字节内容（自动适配本地目录或 S3 存储）。
func (s *Service) ReadBundle(relPath string) ([]byte, error) {
	clean, err := sanitizeRelPath(relPath)
	if err != nil {
		return nil, err
	}
	return DefaultStore().Get(context.Background(), clean)
}

// DeleteBundle 按相对路径安全删除已落盘的代码包（自动适配本地目录或 S3 存储）。
func (s *Service) DeleteBundle(ctx context.Context, relPath string) error {
	if strings.TrimSpace(relPath) == "" {
		return nil
	}
	clean, err := sanitizeRelPath(relPath)
	if err != nil {
		return err
	}
	return DefaultStore().Delete(ctx, clean)
}

// ComputeDepsHash 对依赖清单去除多余空行与首尾空格后计算 SHA-256，确保不同格式等价命中缓存。
func ComputeDepsHash(runtime, rawDeps string) string {
	lines := strings.Split(strings.ReplaceAll(rawDeps, "\r\n", "\n"), "\n")
	norm := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		norm = append(norm, trimmed)
	}
	canonical := runtime + "\n" + strings.Join(norm, "\n")
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

// SignDownloadPath 生成供 Agent 内网拉取代码包的短期 HMAC 签名查询参数（expires 与 sig）。
func SignDownloadPath(relPath string, ttl time.Duration) (int64, string) {
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	expires := time.Now().Add(ttl).Unix()
	return expires, computeHMAC(relPath, expires)
}

// VerifyDownloadSignature 校验 Agent 下载代码包请求中的签名与有效期。
func VerifyDownloadSignature(relPath string, expires int64, sig string) bool {
	if expires < time.Now().Unix() || sig == "" {
		return false
	}
	expected := computeHMAC(relPath, expires)
	return hmac.Equal([]byte(expected), []byte(sig))
}

func computeHMAC(relPath string, expires int64) string {
	secret := strings.TrimSpace(os.Getenv("FNDECK_JWT_SECRET"))
	if secret == "" {
		secret = crypto.ProcessFallbackSecret()
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(relPath))
	mac.Write([]byte("|"))
	mac.Write([]byte(strconv.FormatInt(expires, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

func sanitizeRelPath(p string) (string, error) {
	normalized := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	normalized = strings.TrimPrefix(normalized, "./")
	if normalized == "" || strings.HasPrefix(normalized, "/") || strings.Contains(normalized, ":") {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "文件路径不合法："+p)
	}
	cleaned := filepath.ToSlash(filepath.Clean(normalized))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return "", gerror.NewCode(gcode.CodeValidationFailed, "文件路径禁止包含目录穿越："+p)
	}
	return cleaned, nil
}
