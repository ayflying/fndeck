package edgegateway

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ayflying/fndeck/server/internal/gateway"
)

// sharedBufferPool 供 HTTP ReverseProxy 与 WebSocket Hijack 共用 32KB 缓冲池，
// 大幅降低高并发短请求与万级长连接场景下的堆内存分配和 GC 抖动。
type sharedBufferPool struct {
	pool sync.Pool
}

var edgeBufferPool = &sharedBufferPool{
	pool: sync.Pool{
		New: func() any {
			buf := make([]byte, 32*1024)
			return &buf
		},
	},
}

func (p *sharedBufferPool) Get() []byte {
	return *(p.pool.Get().(*[]byte))
}

func (p *sharedBufferPool) Put(b []byte) {
	if cap(b) < 32*1024 {
		return
	}
	b = b[:32*1024]
	p.pool.Put(&b)
}

// sharedDirectTransport 供直连 Ingress 与跨边缘网关 Peer HTTP 转发复用长连接池，
// 避免每请求新建 http.Transport 导致端口耗尽与频繁 TCP 建连开销。
var sharedDirectTransport = &http.Transport{
	Proxy: http.ProxyFromEnvironment,
	DialContext: (&net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext,
	MaxIdleConns:          512,
	MaxIdleConnsPerHost:   128,
	IdleConnTimeout:       60 * time.Second,
	ResponseHeaderTimeout: 30 * time.Second,
	ForceAttemptHTTP2:     false,
}

// tunnelTransportPool 按节点 UID 缓存轻量 http.Transport，复用连接逻辑并消除高频请求重复分配。
type tunnelTransportPool struct {
	mu sync.RWMutex
	m  map[string]*http.Transport
}

func newTunnelTransportPool() *tunnelTransportPool {
	return &tunnelTransportPool{m: make(map[string]*http.Transport)}
}

func (p *tunnelTransportPool) get(key string, dialFn func(context.Context, string, string) (net.Conn, error)) *http.Transport {
	p.mu.RLock()
	tr := p.m[key]
	p.mu.RUnlock()
	if tr != nil {
		return tr
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if tr = p.m[key]; tr != nil {
		return tr
	}
	tr = &http.Transport{
		DialContext:           dialFn,
		ResponseHeaderTimeout: 30 * time.Second,
		DisableKeepAlives:     true, // 单条代理流绑定单次应用上下文，防止错配路由
	}
	p.m[key] = tr
	return tr
}

// proxyWebSocketHijack 对 WebSocket 升级请求走原生 Hijack 零拷贝双向透传，
// 彻底绕开 httputil.ReverseProxy 的重型包装，将单条并发长连接内存开销压至 ~8KB 级。
func proxyWebSocketHijack(
	w http.ResponseWriter,
	r *http.Request,
	origHost string,
	targetHost string,
	extraHeaders map[string]string,
	dialBackend func(ctx context.Context) (net.Conn, error),
	onFirstResponse func(),
) (status int, egressBytes int64, handled bool) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		return 0, 0, false
	}

	backendConn, err := dialBackend(r.Context())
	if err != nil {
		writeEdgeJSON(w, http.StatusBadGateway, "上游 WebSocket 实例唤醒或连接失败")
		return http.StatusBadGateway, 0, true
	}

	outReq := r.Clone(r.Context())
	outReq.URL.Scheme = "http"
	if targetHost != "" {
		outReq.Host = targetHost
		outReq.URL.Host = targetHost
	}
	for k, v := range extraHeaders {
		if v != "" {
			outReq.Header.Set(k, v)
		}
	}

	if err = outReq.Write(backendConn); err != nil {
		_ = backendConn.Close()
		writeEdgeJSON(w, http.StatusBadGateway, "写入上游 WebSocket 握手请求失败")
		return http.StatusBadGateway, 0, true
	}

	br := bufio.NewReaderSize(backendConn, 4096)
	resp, err := http.ReadResponse(br, outReq)
	if err != nil {
		_ = backendConn.Close()
		writeEdgeJSON(w, http.StatusBadGateway, "读取上游 WebSocket 握手响应失败")
		return http.StatusBadGateway, 0, true
	}
	if onFirstResponse != nil {
		onFirstResponse()
	}
	gateway.SanitizeTenantResponseHeaders(resp.StatusCode, resp.Header, origHost)

	// 上游未返回 101 Switching Protocols 时，按普通 HTTP 错误响应写回客户端
	if resp.StatusCode != http.StatusSwitchingProtocols {
		defer func() {
			_ = resp.Body.Close()
			_ = backendConn.Close()
		}()
		for k, vals := range resp.Header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		n, _ := io.Copy(w, resp.Body)
		return resp.StatusCode, n, true
	}

	clientConn, clientBuf, err := hj.Hijack()
	if err != nil {
		_ = resp.Body.Close()
		_ = backendConn.Close()
		return http.StatusBadGateway, 0, true
	}
	defer func() {
		_ = clientConn.Close()
		_ = backendConn.Close()
	}()

	// 将 101 响应头原样写回已 Hijack 的客户端底层连接
	if err = resp.Write(clientConn); err != nil {
		return http.StatusBadGateway, 0, true
	}

	// 双向零拷贝透传（复用 32KB 缓冲池，同时冲刷客户端与后端 bufio 中可能已预读的粘包帧）
	var (
		wg          sync.WaitGroup
		downWritten int64
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		buf := edgeBufferPool.Get()
		defer edgeBufferPool.Put(buf)
		var src io.Reader = clientConn
		if clientBuf != nil && clientBuf.Reader.Buffered() > 0 {
			src = io.MultiReader(clientBuf.Reader, clientConn)
		}
		_, _ = io.CopyBuffer(backendConn, src, buf)
		if tc, ok := backendConn.(interface{ CloseWrite() error }); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		buf := edgeBufferPool.Get()
		defer edgeBufferPool.Put(buf)
		var src io.Reader = backendConn
		if br.Buffered() > 0 {
			src = io.MultiReader(br, backendConn)
		}
		downWritten, _ = io.CopyBuffer(clientConn, src, buf)
		if tc, ok := clientConn.(interface{ CloseWrite() error }); ok {
			_ = tc.CloseWrite()
		}
	}()
	wg.Wait()
	return http.StatusSwitchingProtocols, downWritten, true
}

func dialDirectURL(ctx context.Context, rawURL string) (net.Conn, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, err
	}
	host := u.Host
	if _, _, splitErr := net.SplitHostPort(host); splitErr != nil {
		if strings.EqualFold(u.Scheme, "https") {
			host = net.JoinHostPort(host, "443")
		} else {
			host = net.JoinHostPort(host, "80")
		}
	}
	var d net.Dialer
	d.Timeout = 5 * time.Second
	d.KeepAlive = 30 * time.Second
	return d.DialContext(ctx, "tcp", host)
}

func newPooledReverseProxy(
	target *url.URL,
	tr http.RoundTripper,
	director func(*http.Request),
	modifyResp func(*http.Response) error,
	errHandler func(http.ResponseWriter, *http.Request, error),
) *httputil.ReverseProxy {
	p := httputil.NewSingleHostReverseProxy(target)
	if director != nil {
		p.Director = director
	}
	p.Transport = tr
	p.BufferPool = edgeBufferPool
	p.FlushInterval = -1
	p.ModifyResponse = modifyResp
	p.ErrorHandler = errHandler
	return p
}
