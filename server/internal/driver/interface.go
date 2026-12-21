// Package driver 定义 Agent 侧统一运行时驱动契约以及跨驱动复用的代码包拉取与代理流转发工具。
package driver

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"net/http"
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

// DownloadAndExtractBundle 从 Hub 签名地址下载代码包、校验 SHA-256 并安全解压到目标目录。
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

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20)) // 限制单代码包最大 64MB
	if err != nil {
		return gerror.Wrap(err, "读取代码包响应失败")
	}
	if expectedSHA != "" {
		sum := sha256.Sum256(raw)
		if !strings.EqualFold(hex.EncodeToString(sum[:]), expectedSHA) {
			return gerror.New("代码包 SHA-256 校验失败，拒绝解压执行")
		}
	}

	if err = os.RemoveAll(destDir); err != nil {
		return gerror.Wrap(err, "清理旧代码目录失败")
	}
	if err = os.MkdirAll(destDir, 0o755); err != nil {
		return gerror.Wrap(err, "创建代码目录失败")
	}

	gzr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return gerror.Wrap(err, "解压 gzip 代码包失败")
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	cleanRoot := filepath.Clean(destDir)
	for {
		hdr, nextErr := tr.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			return gerror.Wrap(nextErr, "解析 tar 代码包失败")
		}
		target := filepath.Join(cleanRoot, filepath.FromSlash(hdr.Name))
		if !strings.HasPrefix(filepath.Clean(target), cleanRoot+string(os.PathSeparator)) && filepath.Clean(target) != cleanRoot {
			return gerror.New("代码包包含越界路径：" + hdr.Name)
		}
		if hdr.Typeflag == tar.TypeDir {
			if err = os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err = os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		f, openErr := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if openErr != nil {
			return openErr
		}
		_, copyErr := io.Copy(f, io.LimitReader(tr, 16<<20))
		_ = f.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

// ExtractBundleBytes 校验并解压 Hub 通过 WebSocket 控制流直接传来的 gzip 代码包。
func ExtractBundleBytes(raw []byte, expectedSHA, destDir string) error {
	if len(raw) == 0 {
		return gerror.New("代码包为空")
	}
	if expectedSHA != "" {
		sum := sha256.Sum256(raw)
		if !strings.EqualFold(hex.EncodeToString(sum[:]), expectedSHA) {
			return gerror.New("代码包 SHA-256 校验失败，拒绝解压执行")
		}
	}
	if err := os.RemoveAll(destDir); err != nil {
		return gerror.Wrap(err, "清理旧代码目录失败")
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return gerror.Wrap(err, "创建代码目录失败")
	}
	gzr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return gerror.Wrap(err, "解压 gzip 代码包失败")
	}
	defer gzr.Close()
	tr := tar.NewReader(gzr)
	cleanRoot := filepath.Clean(destDir)
	for {
		hdr, nextErr := tr.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			return gerror.Wrap(nextErr, "解析 tar 代码包失败")
		}
		target := filepath.Join(destDir, filepath.Clean(hdr.Name))
		if target != cleanRoot && !strings.HasPrefix(target, cleanRoot+string(os.PathSeparator)) {
			return gerror.New("代码包包含越界路径，拒绝解压")
		}
		if hdr.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(f, io.LimitReader(tr, 64<<20))
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

// RelayBidirectional 在代理流与上游目标 TCP 连接之间做全双工字节转发（天然兼容 HTTP/SSE/WebSocket）。
func RelayBidirectional(clientConn net.Conn, clientReader io.Reader, upstream net.Conn) error {
	defer upstream.Close()
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		_, _ = io.Copy(upstream, clientReader)
		if tc, ok := upstream.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(clientConn, upstream)
	}()

	wg.Wait()
	return nil
}
