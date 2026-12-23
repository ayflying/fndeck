package driver

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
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

	// 验证拒绝包含符号链接的恶意 tar 代码包
	var symBuf bytes.Buffer
	symGZ := gzip.NewWriter(&symBuf)
	symTW := tar.NewWriter(symGZ)
	if err := symTW.WriteHeader(&tar.Header{
		Name:     "evil-link",
		Typeflag: tar.TypeSymlink,
		Linkname: "/etc/passwd",
		Mode:     0o777,
	}); err != nil {
		t.Fatal(err)
	}
	_ = symTW.Close()
	_ = symGZ.Close()
	symRaw := symBuf.Bytes()
	symSum := sha256.Sum256(symRaw)
	symSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(symRaw)
	}))
	defer symSrv.Close()
	if err := DownloadAndExtractBundle(context.Background(), symSrv.URL+"/a", hex.EncodeToString(symSum[:]), filepath.Join(t.TempDir(), "sym")); err == nil {
		t.Fatal("包含符号链接的 tar 包必须被拒绝解压")
	}
}

func TestRelayBidirectionalPropagatesUpstreamCloseOverYamux(t *testing.T) {
	// 模拟上游容器（遵循 RFC 6455 §7.1.1）：收到客户端 Close 帧后回发 Close 帧并立即关闭 TCP，
	// 客户端则等待收到 Close 帧与服务端 TCP FIN 后再关闭自身连接，验证 yamux 代理转发不会双方互等死锁。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听测试 TCP 失败: %v", err)
	}
	defer ln.Close()

	closeReq := []byte{0x88, 0x05, 0x03, 0xe8, 'b', 'y', 'e'}
	closeAck := []byte{0x88, 0x05, 0x03, 0xe8, 'b', 'y', 'e'}

	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, len(closeReq))
		if _, readErr := io.ReadFull(conn, buf); readErr != nil {
			return
		}
		_, _ = conn.Write(closeAck)
	}()

	cPipe, sPipe := net.Pipe()
	clientSess, err := yamux.Client(cPipe, nil)
	if err != nil {
		t.Fatalf("创建 yamux 客户端失败: %v", err)
	}
	defer clientSess.Close()
	serverSess, err := yamux.Server(sPipe, nil)
	if err != nil {
		t.Fatalf("创建 yamux 服务端失败: %v", err)
	}
	defer serverSess.Close()

	relayDone := make(chan error, 1)
	go func() {
		st, accErr := serverSess.AcceptStream()
		if accErr != nil {
			relayDone <- accErr
			return
		}
		defer st.Close()
		upstream, dialErr := net.Dial("tcp", ln.Addr().String())
		if dialErr != nil {
			relayDone <- dialErr
			return
		}
		relayDone <- RelayBidirectional(st, bufio.NewReader(st), upstream)
	}()

	clientStream, err := clientSess.OpenStream()
	if err != nil {
		t.Fatalf("打开 yamux 代理流失败: %v", err)
	}
	defer clientStream.Close()

	if _, err = clientStream.Write(closeReq); err != nil {
		t.Fatalf("发送 Close 帧失败: %v", err)
	}

	// 客户端不主动 Close，必须能完整读到 Close 回执并紧接着收到 EOF（flagFIN）
	_ = clientStream.SetReadDeadline(time.Now().Add(2 * time.Second))
	got, err := io.ReadAll(clientStream)
	if err != nil {
		t.Fatalf("等待服务端 Close 回执与 FIN 失败（发生挂起或超时）: %v", err)
	}
	if !bytes.Equal(got, closeAck) {
		t.Fatalf("收到回执字节不符: got=%x want=%x", got, closeAck)
	}

	select {
	case rErr := <-relayDone:
		if rErr != nil {
			t.Fatalf("RelayBidirectional 返回错误: %v", rErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("RelayBidirectional 未在服务端关闭后及时退出，存在协程/连接计数泄漏风险")
	}
}
