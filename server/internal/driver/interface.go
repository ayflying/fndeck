// Package driver 定义 Agent 侧统一运行时驱动契约以及跨驱动复用的代码包拉取与代理流转发工具。
package driver

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// RuntimeDriver 统一约束 docker 与 k3s-knative 两种底层执行驱动的能力边界。
type RuntimeDriver interface {
	tunnel.ControlHandler
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

const (
	maxBundleBytes         = 64 << 20  // 单代码包压缩体积最大 64MB
	maxExtractedTotalBytes = 128 << 20 // 解压后累计总大小上限 128MB（防 Tar/Gzip 压缩炸弹）
	maxExtractedFiles      = 5000      // 单包最多解压文件/目录条目数
)

// ResolveArtifactDownloadURL 结合 Agent 自身已连通的 HubWSURL（如 ws://10.7.122.184:18000/agent/connect
// 或 ws://127.0.0.1:18000/agent/connect）改写 Hub 内部签名下载地址，使每个算力节点都自动走各自到 Hub
// 最快的 P2P/本机直连 HTTP 链路，无需绕行公网转发域名，也不受 Hub 容器内网别名配置影响；
// 若目标不是 Hub 内部下载路径（例如外部 S3 预签名直链），则保持原 URL 不变。
func ResolveArtifactDownloadURL(hubWSURL, artifactURL string) string {
	rawArtifact := strings.TrimSpace(artifactURL)
	rawWS := strings.TrimSpace(hubWSURL)
	if idx := strings.IndexByte(rawWS, ','); idx >= 0 {
		rawWS = strings.TrimSpace(rawWS[:idx])
	}
	if rawArtifact == "" || rawWS == "" {
		return rawArtifact
	}
	au, err := url.Parse(rawArtifact)
	if err != nil || !strings.HasSuffix(strings.TrimRight(au.Path, "/"), "/internal/artifacts/download") {
		return rawArtifact
	}
	wu, err := url.Parse(rawWS)
	if err != nil || wu.Host == "" {
		return rawArtifact
	}
	scheme := strings.ToLower(wu.Scheme)
	switch scheme {
	case "ws":
		scheme = "http"
	case "wss":
		scheme = "https"
	case "http", "https":
	default:
		return rawArtifact
	}
	basePath := strings.TrimRight(wu.Path, "/")
	basePath = strings.TrimSuffix(basePath, "/agent/connect")
	resolved := &url.URL{
		Scheme:   scheme,
		Host:     wu.Host,
		Path:     basePath + "/internal/artifacts/download",
		RawQuery: au.RawQuery,
	}
	return resolved.String()
}

// DownloadAndExtractBundle 通过独立 HTTP 连接流式下载代码包至临时文件，边下边校验 SHA-256 后安全解压。
// 相比将代码包塞入 WebSocket 控制流，避免 Base64 膨胀、整包常驻内存以及大包阻塞隧道心跳与业务转发。
func DownloadAndExtractBundle(ctx context.Context, artifactURL, expectedSHA, destDir string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, artifactURL, nil)
	if err != nil {
		return gerror.Wrap(err, "构造代码包下载请求失败")
	}
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return gerror.Wrap(err, "下载代码包失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return gerror.Newf("下载代码包返回异常状态码：%d", resp.StatusCode)
	}

	tmpFile, err := os.CreateTemp("", "fndeck-bundle-*.tar.gz")
	if err != nil {
		return gerror.Wrap(err, "创建代码包临时文件失败")
	}
	tmpPath := tmpFile.Name()
	defer func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
	}()

	hasher := sha256.New()
	written, err := io.Copy(tmpFile, io.TeeReader(io.LimitReader(resp.Body, maxBundleBytes+1), hasher))
	if err != nil {
		return gerror.Wrap(err, "流式写入代码包失败")
	}
	if written == 0 {
		return gerror.New("下载到的代码包为空")
	}
	if written > maxBundleBytes {
		return gerror.Newf("代码包超过单包上限（最大 %d MB）", maxBundleBytes/(1024*1024))
	}
	if expectedSHA != "" {
		if !strings.EqualFold(hex.EncodeToString(hasher.Sum(nil)), expectedSHA) {
			return gerror.New("代码包 SHA-256 校验失败，拒绝解压执行")
		}
	}
	if _, err = tmpFile.Seek(0, io.SeekStart); err != nil {
		return gerror.Wrap(err, "重置代码包读取位置失败")
	}

	if err = os.RemoveAll(destDir); err != nil {
		return gerror.Wrap(err, "清理旧代码目录失败")
	}
	if err = os.MkdirAll(destDir, 0o755); err != nil {
		return gerror.Wrap(err, "创建代码目录失败")
	}

	gzr, err := gzip.NewReader(tmpFile)
	if err != nil {
		return gerror.Wrap(err, "解压 gzip 代码包失败")
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	cleanRoot := filepath.Clean(destDir)
	var (
		totalExtracted int64
		entryCount     int
	)
	for {
		hdr, nextErr := tr.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			return gerror.Wrap(nextErr, "解析 tar 代码包失败")
		}
		entryCount++
		if entryCount > maxExtractedFiles {
			return gerror.Newf("代码包文件数量超过上限（最多 %d 个）", maxExtractedFiles)
		}
		// 严禁软链接、硬链接、设备节点与管道等非常规 tar 条目
		switch hdr.Typeflag {
		case tar.TypeDir, tar.TypeReg, tar.TypeRegA:
		default:
			return gerror.Newf("代码包包含不受支持的文件类型（%d）：%s", hdr.Typeflag, hdr.Name)
		}
		target := filepath.Join(cleanRoot, filepath.FromSlash(filepath.Clean(hdr.Name)))
		if !strings.HasPrefix(filepath.Clean(target), cleanRoot+string(os.PathSeparator)) && filepath.Clean(target) != cleanRoot {
			return gerror.New("代码包包含越界路径：" + hdr.Name)
		}
		if hdr.Typeflag == tar.TypeDir || hdr.FileInfo().IsDir() {
			if err = os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err = os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		remain := maxExtractedTotalBytes - totalExtracted
		if remain <= 0 {
			return gerror.Newf("代码包解压后总大小超过上限（最大 %d MB）", maxExtractedTotalBytes/(1024*1024))
		}
		f, openErr := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if openErr != nil {
			return openErr
		}
		n, copyErr := io.Copy(f, io.LimitReader(tr, remain+1))
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		totalExtracted += n
		if totalExtracted > maxExtractedTotalBytes {
			return gerror.Newf("代码包解压后总大小超过上限（最大 %d MB）", maxExtractedTotalBytes/(1024*1024))
		}
	}
	return nil
}

// RelayBidirectional 在代理流与上游目标 TCP 连接之间做全双工字节转发（天然兼容 HTTP/SSE/WebSocket）。
// 设计边界（遵循 RFC 6455 §7.1.1 优雅关闭防死锁）：
// 上游容器（如 Bun/Node WebSocket）在回发 Close 握手帧后会主动关闭 TCP，导致 upstream→client 方向立刻返回 EOF；
// 此时必须同步向 clientConn 传递写半关闭（若不支持 CloseWrite 如 yamux.Stream，则直接 Close 有序下发 flagFIN），
// 避免 Hub 反向代理与客户端一直等待服务端 FIN、同时 client→upstream 方向也在等客户端断连而造成双方死锁挂起。
func RelayBidirectional(clientConn net.Conn, clientReader io.Reader, upstream net.Conn) error {
	defer upstream.Close()
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		_, _ = io.Copy(upstream, clientReader)
		if cw, ok := upstream.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(clientConn, upstream)
		if cw, ok := clientConn.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		} else {
			_ = clientConn.Close()
			// hashicorp/yamux 的 Close() 仅关闭本端写方向（下发 flagFIN），不会主动打断阻塞中的 Read()；
			// 此时上游已完全结束响应，附带短暂读截止时间既允许对端正常回传 FIN，也防止弱网/半开连接导致另一协程与 activeConns 永久泄漏。
			_ = clientConn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		}
	}()

	wg.Wait()
	return nil
}
