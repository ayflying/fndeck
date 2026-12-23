package auth

import (
	"bytes"
	"context"
	"encoding/base64"
	"testing"

	"github.com/ayflying/fndeck/server/internal/service/artifact"
)

func TestValidateAvatarURL(t *testing.T) {
	valid := []string{
		"",
		"https://cdn.example.com/a.png",
		"http://cdn.example.com/a.jpg",
		"/api/v1/auth/avatars/u_12_1700000000.webp",
	}
	for _, u := range valid {
		if err := validateAvatarURL(u); err != nil {
			t.Fatalf("合法头像地址不应被拒绝 %q: %v", u, err)
		}
	}

	invalid := []string{
		"javascript:alert(1)",
		"data:image/png;base64,AAAA",
		"/api/v1/auth/avatars/../secret.png",
		"/etc/passwd",
		"ftp://example.com/a.png",
	}
	for _, u := range invalid {
		if err := validateAvatarURL(u); err == nil {
			t.Fatalf("非法头像地址应被拒绝: %q", u)
		}
	}
}

func TestDecodeAndReadAvatarImage(t *testing.T) {
	// 最小合法 1x1 透明 PNG
	pngBytes := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4,
		0x89, 0x00, 0x00, 0x00, 0x0A, 0x49, 0x44, 0x41,
		0x54, 0x78, 0x9C, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0D, 0x0A, 0x2D, 0xB4, 0x00,
		0x00, 0x00, 0x00, 0x49, 0x45, 0x4E, 0x44, 0xAE,
		0x42, 0x60, 0x82,
	}
	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	got, ext, err := decodeAvatarImage(dataURI)
	if err != nil {
		t.Fatalf("合法 PNG DataURI 解码失败: %v", err)
	}
	if ext != "png" || !bytes.Equal(got, pngBytes) {
		t.Fatalf("PNG 解码结果不符: ext=%s len=%d", ext, len(got))
	}

	// 伪造图片头（纯 HTML/JS 文本）必须被魔数白名单拦截
	htmlB64 := base64.StdEncoding.EncodeToString([]byte("<script>alert(1)</script>"))
	if _, _, err := decodeAvatarImage("data:image/png;base64," + htmlB64); err == nil {
		t.Fatalf("非图片内容应被魔数校验拒绝")
	}

	// 持久化存储与安全读取（校验路径穿越防护）
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())
	if err := artifact.ApplyDynamicS3Config(artifact.S3Config{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(artifact.ResetDefaultStore)

	ctx := context.Background()
	fname := "u_7_1730000001.png"
	if err := artifact.DefaultStore().Put(ctx, avatarStorageDir+fname, pngBytes); err != nil {
		t.Fatalf("写入头像失败: %v", err)
	}
	readRaw, ct, err := ReadAvatar(ctx, fname)
	if err != nil {
		t.Fatalf("读取头像失败: %v", err)
	}
	if ct != "image/png" || !bytes.Equal(readRaw, pngBytes) {
		t.Fatalf("读取头像内容不符: ct=%s len=%d", ct, len(readRaw))
	}
	if _, _, err := ReadAvatar(ctx, "../secret.png"); err == nil {
		t.Fatalf("路径穿越文件名必须被拒绝")
	}
}
