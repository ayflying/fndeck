package app

import (
	"encoding/base64"
	"reflect"
	"testing"

	v1 "github.com/ayflying/fndeck/server/api/app/v1"
	"github.com/ayflying/fndeck/server/internal/service/artifact"
)

func TestReadReleaseFiles(t *testing.T) {
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())
	if err := artifact.ApplyDynamicS3Config(artifact.S3Config{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(artifact.ResetDefaultStore)
	s := &Service{artifactSvc: artifact.New()}
	bundle, err := s.artifactSvc.SaveCodeBundleBytes(1, 2, "node", map[string][]byte{
		"src/index.js": []byte("// 中文"),
		"src/empty":    {},
		"src/a.bin":    {0, 1},
		"src/b.bin":    {255},
	}, "", "src/index.js")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.readReleaseFiles(bundle.RelPath)
	if err != nil {
		t.Fatal(err)
	}
	want := []v1.ReleaseFile{
		{Path: "src/a.bin", Size: 2, Binary: true, Content: "AAE="},
		{Path: "src/b.bin", Size: 1, Binary: true, Content: "/w=="},
		{Path: "src/empty"},
		{Path: "src/index.js", Size: 9, Content: "// 中文"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("版本文件与归档不符：%+v", got)
	}
}

func TestReadReleaseFilesRestoresLegacyBase64Entries(t *testing.T) {
	t.Setenv("FNDECK_ARTIFACT_DIR", t.TempDir())
	if err := artifact.ApplyDynamicS3Config(artifact.S3Config{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(artifact.ResetDefaultStore)
	s := &Service{artifactSvc: artifact.New()}
	jsText := "export const ok = true;\n"
	webpBin := []byte{0x52, 0x49, 0x46, 0x46, 0x00, 0xFF}
	bundle, err := s.artifactSvc.SaveCodeBundleBytes(1, 3, "bun", map[string][]byte{
		"assets/app.js": []byte("base64:" + base64.StdEncoding.EncodeToString([]byte(jsText))),
		"ui/bg.webp":    []byte("base64:" + base64.StdEncoding.EncodeToString(webpBin)),
		"assets/bad.js": []byte("base64:"),
	}, "", "assets/app.js")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.readReleaseFiles(bundle.RelPath)
	if err != nil {
		t.Fatal(err)
	}
	want := []v1.ReleaseFile{
		{Path: "assets/app.js", Size: len(jsText), Binary: false, Content: jsText},
		{Path: "assets/bad.js", Size: len("base64:"), Binary: false, Content: "base64:"},
		{Path: "ui/bg.webp", Size: len(webpBin), Binary: true, Content: base64.StdEncoding.EncodeToString(webpBin)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("历史 base64 归档兼容还原不符:\ngot =%+v\nwant=%+v", got, want)
	}
}
