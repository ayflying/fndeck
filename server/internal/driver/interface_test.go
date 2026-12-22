package driver

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveArtifactDownloadURL(t *testing.T) {
	cases := []struct {
		name        string
		hubWSURL    string
		artifactURL string
		want        string
	}{
		{
			name:        "本机回环节点优先走127.0.0.1直连",
			hubWSURL:    "ws://127.0.0.1:18000/agent/connect",
			artifactURL: "https://fn.yunloli.cn/internal/artifacts/download?path=app-1%2Fv1.tar.gz&expires=123&sig=abc",
			want:        "http://127.0.0.1:18000/internal/artifacts/download?path=app-1%2Fv1.tar.gz&expires=123&sig=abc",
		},
		{
			name:        "P2P组网节点优先走P2P内网IP绕开FRP域名",
			hubWSURL:    "ws://10.7.122.184:18000/agent/connect",
			artifactURL: "http://fn.yunloli.cn/internal/artifacts/download?path=app-2%2Fv3.tar.gz&sig=xyz",
			want:        "http://10.7.122.184:18000/internal/artifacts/download?path=app-2%2Fv3.tar.gz&sig=xyz",
		},
		{
			name:        "公网WSS节点自动转HTTPS并保留子路径前缀",
			hubWSURL:    "wss://fn.yunloli.cn/fndeck/agent/connect",
			artifactURL: "http://hub:8000/internal/artifacts/download?path=a.tar.gz",
			want:        "https://fn.yunloli.cn/fndeck/internal/artifacts/download?path=a.tar.gz",
		},
		{
			name:        "外部对象存储预签名URL原样透传不改写",
			hubWSURL:    "ws://10.7.122.184:18000/agent/connect",
			artifactURL: "https://s3.example.com/bucket/app-1/v1.tar.gz?X-Amz-Signature=ok",
			want:        "https://s3.example.com/bucket/app-1/v1.tar.gz?X-Amz-Signature=ok",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveArtifactDownloadURL(tc.hubWSURL, tc.artifactURL); got != tc.want {
				t.Fatalf("ResolveArtifactDownloadURL() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDownloadAndExtractBundleStreaming(t *testing.T) {
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	body := []byte("console.log('ok');")
	if err := tw.WriteHeader(&tar.Header{Name: "index.js", Mode: 0o644, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	sum := sha256.Sum256(raw)
	shaHex := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(raw)
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "app-1-v1")
	if err := DownloadAndExtractBundle(context.Background(), srv.URL+"/internal/artifacts/download?path=a", shaHex, dest); err != nil {
		t.Fatalf("流式下载解压失败: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "index.js"))
	if err != nil || string(got) != string(body) {
		t.Fatalf("解压文件内容不符: got=%q err=%v", string(got), err)
	}

	if err := DownloadAndExtractBundle(context.Background(), srv.URL+"/internal/artifacts/download?path=a", "deadbeef", dest); err == nil {
		t.Fatalf("SHA-256 不匹配时必须拒绝解压")
	}
}
