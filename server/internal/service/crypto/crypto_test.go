package crypto

import (
	"testing"
)

func TestPasswordAndTokenAndSecret(t *testing.T) {
	hash, err := HashPassword("StrongPass#2026")
	if err != nil {
		t.Fatalf("HashPassword 失败: %v", err)
	}
	if !VerifyPassword("StrongPass#2026", hash) {
		t.Fatalf("正确密码校验应通过")
	}
	if VerifyPassword("WrongPass", hash) {
		t.Fatalf("错误密码校验应失败")
	}

	tok, err := GenerateRandomToken("fnd_", 32)
	if err != nil {
		t.Fatalf("GenerateRandomToken 失败: %v", err)
	}
	if len(tok) != len("fnd_")+64 {
		t.Fatalf("随机令牌长度异常: %d", len(tok))
	}
	if len(SHA256Hex(tok)) != 64 {
		t.Fatalf("SHA256Hex 长度应为 64")
	}

	t.Setenv("FNDECK_MASTER_KEY", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	cipherText, err := EncryptSecret("sk-test-openai-secret-key")
	if err != nil {
		t.Fatalf("EncryptSecret 失败: %v", err)
	}
	if cipherText == "sk-test-openai-secret-key" {
		t.Fatalf("密文不应等于明文")
	}
	plainText, err := DecryptSecret(cipherText)
	if err != nil {
		t.Fatalf("DecryptSecret 失败: %v", err)
	}
	if plainText != "sk-test-openai-secret-key" {
		t.Fatalf("解密结果不一致: got=%q", plainText)
	}
}
