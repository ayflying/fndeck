// Package crypto 提供密码哈希、随机令牌生成、SHA-256 摘要及 AES-256-GCM 对称加解密能力。
// 统一收口敏感凭据处理，供认证模块、PAT 模块、应用环境变量加密及独立 PG 连接串加密共用。
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/gogf/gf/v2/errors/gerror"
	"golang.org/x/crypto/bcrypt"
)

var (
	fallbackSecretOnce sync.Once
	fallbackSecretVal  string
)

// ProcessFallbackSecret 当内部短期签名所需的密钥环境变量未设置时，返回进程级一次性密码学随机密钥，
// 彻底杜绝源码硬编码固定兜底密钥被公开伪造签名，同时保证单进程测试场景无需额外配置即可运行。
func ProcessFallbackSecret() string {
	fallbackSecretOnce.Do(func() {
		buf := make([]byte, 32)
		if _, err := io.ReadFull(rand.Reader, buf); err == nil {
			fallbackSecretVal = hex.EncodeToString(buf)
		}
	})
	return fallbackSecretVal
}

// HashPassword 使用 bcrypt 对明文密码生成单向哈希。
func HashPassword(plain string) (string, error) {
	hashed, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.DefaultCost)
	if err != nil {
		return "", gerror.Wrap(err, "生成密码哈希失败")
	}
	return string(hashed), nil
}

// VerifyPassword 校验明文密码与已存储的 bcrypt 哈希是否匹配。
func VerifyPassword(plain, hashed string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hashed), []byte(plain)) == nil
}

// GenerateRandomToken 生成指定随机字节数的十六进制令牌并附带统一前缀（如 fnd_）。
func GenerateRandomToken(prefix string, byteLen int) (string, error) {
	if byteLen <= 0 {
		byteLen = 32
	}
	buf := make([]byte, byteLen)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", gerror.Wrap(err, "生成随机令牌失败")
	}
	return prefix + hex.EncodeToString(buf), nil
}

// SHA256Hex 计算字符串的 SHA-256 小写十六进制摘要（64 字符），用于令牌哈希入库。
func SHA256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// loadMasterKey 从环境变量 FNDECK_MASTER_KEY 解析 32 字节 AES-256 主密钥。
// 支持 64 位十六进制字符串或标准 Base64 编码的 32 字节密钥。
func loadMasterKey() ([]byte, error) {
	raw := strings.TrimSpace(os.Getenv("FNDECK_MASTER_KEY"))
	if raw == "" {
		return nil, gerror.New("未配置环境变量 FNDECK_MASTER_KEY")
	}
	if decoded, err := hex.DecodeString(raw); err == nil && len(decoded) == 32 {
		return decoded, nil
	}
	if decoded, err := base64.StdEncoding.DecodeString(raw); err == nil && len(decoded) == 32 {
		return decoded, nil
	}
	return nil, gerror.New("FNDECK_MASTER_KEY 必须为 32 字节的十六进制或 Base64 编码密钥")
}

// EncryptSecret 使用 AES-256-GCM 加密敏感文本，返回 Base64(nonce || ciphertext)。
func EncryptSecret(plaintext string) (string, error) {
	key, err := loadMasterKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", gerror.Wrap(err, "初始化 AES 加密器失败")
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", gerror.Wrap(err, "初始化 GCM 模式失败")
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return "", gerror.Wrap(err, "生成加密随机向量失败")
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptSecret 使用 AES-256-GCM 解密 EncryptSecret 生成的 Base64 密文。
func DecryptSecret(cipherB64 string) (string, error) {
	key, err := loadMasterKey()
	if err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.DecodeString(cipherB64)
	if err != nil {
		return "", gerror.Wrap(err, "密文 Base64 解码失败")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", gerror.Wrap(err, "初始化 AES 解密器失败")
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", gerror.Wrap(err, "初始化 GCM 模式失败")
	}
	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return "", gerror.New("密文长度不合法")
	}
	plain, err := gcm.Open(nil, raw[:nonceSize], raw[nonceSize:], nil)
	if err != nil {
		return "", gerror.Wrap(err, "密文校验或解密失败")
	}
	return string(plain), nil
}
