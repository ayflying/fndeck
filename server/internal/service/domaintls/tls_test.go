package domaintls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"
)

func generateTestCertPEM(t *testing.T, dnsNames []string, notBefore, notAfter time.Time) (string, string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("生成测试私钥失败: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsNames[0]},
		DNSNames:     dnsNames,
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("签发测试证书失败: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("序列化测试私钥失败: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return string(certPEM), string(keyPEM)
}

func TestValidateAndParseCert(t *testing.T) {
	now := time.Now()
	certPEM, keyPEM := generateTestCertPEM(t, []string{"api.example.com", "*.sub.example.com"}, now.Add(-time.Hour), now.Add(24*time.Hour))

	// 1. 正常匹配精确域名与泛域名
	sub, notAfter, dnsNames, err := ValidateAndParseCert("api.example.com", certPEM, keyPEM)
	if err != nil {
		t.Fatalf("有效证书应校验通过: %v", err)
	}
	if sub != "api.example.com" || notAfter == "" || len(dnsNames) != 2 {
		t.Fatalf("证书摘要解析异常: sub=%q notAfter=%q dnsNames=%v", sub, notAfter, dnsNames)
	}
	if _, _, _, err = ValidateAndParseCert("foo.sub.example.com", certPEM, keyPEM); err != nil {
		t.Fatalf("通配符 SAN 证书应覆盖子域名: %v", err)
	}

	// 2. 域名不匹配应被拒绝
	if _, _, _, err = ValidateAndParseCert("other.domain.com", certPEM, keyPEM); err == nil {
		t.Fatalf("不匹配目标域名的证书应校验失败")
	}

	// 3. 已过期证书应被拒绝
	expCert, expKey := generateTestCertPEM(t, []string{"api.example.com"}, now.Add(-48*time.Hour), now.Add(-24*time.Hour))
	if _, _, _, err = ValidateAndParseCert("api.example.com", expCert, expKey); err == nil {
		t.Fatalf("已过期证书应校验失败")
	}

	// 4. 证书与私钥不匹配应被拒绝
	if _, _, _, err = ValidateAndParseCert("api.example.com", certPEM, expKey); err == nil {
		t.Fatalf("证书与私钥不匹配应校验失败")
	}

	// 5. URL 拼接验证
	if got := BuildDomainURL("api.example.com", true); got != "https://api.example.com" {
		t.Fatalf("HTTPS URL 错误: %q", got)
	}
	if got := BuildDomainURL("api.example.com", false); got != "http://api.example.com" {
		t.Fatalf("HTTP URL 错误: %q", got)
	}
}
