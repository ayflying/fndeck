package tunnel

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

const (
	quicUDPAlpn         = "fndeck-udp-v1"
	quicDatagramVersion = byte(1)
	quicDatagramHdrSize = 16 // [1B ver][8B appID][2B containerPort][4B sessionID][1B flags]
	quicUDPIdleTimeout  = 60 * time.Second
	maxAgentUDPSessions = 16384 // 防止异常 UDP 伪造源端口泛洪耗尽 Agent 宿主机文件描述符
)

type quicAuthReq struct {
	NodeUID    string `json:"node_uid"`
	AgentToken string `json:"agent_token"`
}

type quicAuthResp struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// EncodeUDPDatagramFrame 将四层 UDP/KCP 报文编码为紧凑 16 字节二进制帧，热路径零 JSON 序列化开销。
func EncodeUDPDatagramFrame(appID int64, containerPort uint16, sessionID uint32, payload []byte) []byte {
	frame := make([]byte, quicDatagramHdrSize+len(payload))
	frame[0] = quicDatagramVersion
	binary.BigEndian.PutUint64(frame[1:9], uint64(appID))
	binary.BigEndian.PutUint16(frame[9:11], containerPort)
	binary.BigEndian.PutUint32(frame[11:15], sessionID)
	frame[15] = 0
	copy(frame[quicDatagramHdrSize:], payload)
	return frame
}

// DecodeUDPDatagramFrame 解码紧凑 16 字节二进制 UDP/KCP 数据报帧。
func DecodeUDPDatagramFrame(frame []byte) (appID int64, containerPort uint16, sessionID uint32, payload []byte, ok bool) {
	if len(frame) < quicDatagramHdrSize || frame[0] != quicDatagramVersion {
		return 0, 0, 0, nil, false
	}
	appID = int64(binary.BigEndian.Uint64(frame[1:9]))
	containerPort = binary.BigEndian.Uint16(frame[9:11])
	sessionID = binary.BigEndian.Uint32(frame[11:15])
	payload = frame[quicDatagramHdrSize:]
	return appID, containerPort, sessionID, payload, true
}

// QuicUDPServer 运行在纯边缘网关侧，基于 RFC 9221 QUIC Unreliable Datagrams
// 为位于 NAT 后的算力节点 Agent 提供无队头阻塞的原生 UDP/KCP 穿透通道（杜绝 TCP-over-TCP 退化）。
type QuicUDPServer struct {
	listenAddr string
	verifyFn   func(nodeUID, token string) bool

	mu        sync.RWMutex
	listener  *quic.Listener
	conns     map[string]*quic.Conn
	replySink func(nodeUID string, appID int64, containerPort uint16, sessionID uint32, payload []byte)
}

// NewQuicUDPServer 创建边缘网关侧 QUIC Datagram UDP 隧道服务端。
func NewQuicUDPServer(listenAddr string, verifyFn func(nodeUID, token string) bool) *QuicUDPServer {
	return &QuicUDPServer{
		listenAddr: strings.TrimSpace(listenAddr),
		verifyFn:   verifyFn,
		conns:      make(map[string]*quic.Conn),
	}
}

// SetReplySink 注册收到 Agent 回传 UDP 数据报时的回调，用于回写给公网玩家 UDP 会话。
func (s *QuicUDPServer) SetReplySink(fn func(nodeUID string, appID int64, containerPort uint16, sessionID uint32, payload []byte)) {
	s.mu.Lock()
	s.replySink = fn
	s.mu.Unlock()
}

// Start 启动 QUIC UDP 监听并返回实际监听地址（支持 ":0" 随机端口供单元测试）。
func (s *QuicUDPServer) Start(ctx context.Context) (string, error) {
	tlsConf, err := generateEphemeralQuicTLSConfig()
	if err != nil {
		return "", err
	}
	qConf := &quic.Config{
		EnableDatagrams: true,
		KeepAlivePeriod: 30 * time.Second,
		MaxIdleTimeout:  90 * time.Second,
	}
	ln, err := quic.ListenAddr(s.listenAddr, tlsConf, qConf)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.listener = ln
	s.mu.Unlock()

	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	go s.acceptLoop(ctx, ln)
	return ln.Addr().String(), nil
}

// HasNode 判断目标算力节点当前是否已建立活跃的 QUIC UDP 隧道。
func (s *QuicUDPServer) HasNode(nodeUID string) bool {
	s.mu.RLock()
	_, ok := s.conns[strings.TrimSpace(nodeUID)]
	s.mu.RUnlock()
	return ok
}

// SendToNode 将来自公网客户端的 UDP/KCP 原始报文通过 QUIC Unreliable Datagram 透传给目标 Agent。
func (s *QuicUDPServer) SendToNode(nodeUID string, appID int64, containerPort uint16, sessionID uint32, payload []byte) error {
	s.mu.RLock()
	conn := s.conns[strings.TrimSpace(nodeUID)]
	s.mu.RUnlock()
	if conn == nil {
		return fmt.Errorf("节点 %s 未建立 QUIC UDP 隧道", nodeUID)
	}
	frame := EncodeUDPDatagramFrame(appID, containerPort, sessionID, payload)
	return conn.SendDatagram(frame)
}

func (s *QuicUDPServer) acceptLoop(ctx context.Context, ln *quic.Listener) {
	for {
		conn, err := ln.Accept(ctx)
		if err != nil {
			return
		}
		go s.handleConn(ctx, conn)
	}
}

func (s *QuicUDPServer) handleConn(ctx context.Context, conn *quic.Conn) {
	authCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	st, err := conn.AcceptStream(authCtx)
	cancel()
	if err != nil {
		_ = conn.CloseWithError(1, "auth stream timeout")
		return
	}
	var req quicAuthReq
	if decErr := json.NewDecoder(st).Decode(&req); decErr != nil {
		_ = st.Close()
		_ = conn.CloseWithError(2, "invalid auth payload")
		return
	}
	nodeUID := strings.TrimSpace(req.NodeUID)
	if nodeUID == "" || s.verifyFn == nil || !s.verifyFn(nodeUID, strings.TrimSpace(req.AgentToken)) {
		_ = json.NewEncoder(st).Encode(quicAuthResp{OK: false, Error: "unauthorized"})
		_ = st.Close()
		_ = conn.CloseWithError(3, "unauthorized")
		return
	}
	_ = json.NewEncoder(st).Encode(quicAuthResp{OK: true})
	_ = st.Close()

	s.mu.Lock()
	if old := s.conns[nodeUID]; old != nil && old != conn {
		_ = old.CloseWithError(0, "replaced")
	}
	s.conns[nodeUID] = conn
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if cur := s.conns[nodeUID]; cur == conn {
			delete(s.conns, nodeUID)
		}
		s.mu.Unlock()
		_ = conn.CloseWithError(0, "closed")
	}()

	for {
		frame, recvErr := conn.ReceiveDatagram(ctx)
		if recvErr != nil {
			return
		}
		appID, cPort, sessID, payload, ok := DecodeUDPDatagramFrame(frame)
		if !ok {
			continue
		}
		s.mu.RLock()
		sink := s.replySink
		s.mu.RUnlock()
		if sink != nil {
			sink(nodeUID, appID, cPort, sessID, payload)
		}
	}
}

type agentUDPSession struct {
	conn       *net.UDPConn
	lastActive int64
}

// RunQuicUDPClient 在 Agent 侧维持到指定边缘网关的 QUIC Datagram UDP 隧道，
// 收到公网 UDP/KCP 报文后按 sessionID 复用本地 UDP Socket 转发至目标容器端口，并将回包原路送回边缘网关。
func RunQuicUDPClient(ctx context.Context, quicAddr, nodeUID, agentToken string, resolver UDPProxyHandler) error {
	tlsConf := &tls.Config{
		InsecureSkipVerify: true, // 边缘网关使用临时自签证书，真实身份依赖 stream 0 上的 AgentToken 鉴权
		NextProtos:         []string{quicUDPAlpn},
	}
	qConf := &quic.Config{
		EnableDatagrams: true,
		KeepAlivePeriod: 30 * time.Second,
		MaxIdleTimeout:  90 * time.Second,
	}
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	conn, err := quic.DialAddr(dialCtx, strings.TrimSpace(quicAddr), tlsConf, qConf)
	cancel()
	if err != nil {
		return err
	}
	defer conn.CloseWithError(0, "client exit")

	st, err := conn.OpenStreamSync(ctx)
	if err != nil {
		return err
	}
	if err = json.NewEncoder(st).Encode(quicAuthReq{NodeUID: nodeUID, AgentToken: agentToken}); err != nil {
		_ = st.Close()
		return err
	}
	var resp quicAuthResp
	if err = json.NewDecoder(st).Decode(&resp); err != nil || !resp.OK {
		_ = st.Close()
		return fmt.Errorf("QUIC UDP 隧道认证失败: %s", resp.Error)
	}
	_ = st.Close()

	var (
		sessMu   sync.Mutex
		sessions = make(map[string]*agentUDPSession)
	)
	defer func() {
		sessMu.Lock()
		for k, s := range sessions {
			_ = s.conn.Close()
			delete(sessions, k)
		}
		sessMu.Unlock()
	}()

	// 定时回收空闲超过 60s 的本地 UDP 映射句柄，防止长时间运行文件描述符泄漏
	reapDone := make(chan struct{})
	defer close(reapDone)
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-reapDone:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				cutoff := time.Now().Add(-quicUDPIdleTimeout).UnixNano()
				sessMu.Lock()
				for k, s := range sessions {
					if s.lastActive < cutoff {
						_ = s.conn.Close()
						delete(sessions, k)
					}
				}
				sessMu.Unlock()
			}
		}
	}()

	for {
		frame, recvErr := conn.ReceiveDatagram(ctx)
		if recvErr != nil {
			return recvErr
		}
		appID, cPort, sessID, payload, ok := DecodeUDPDatagramFrame(frame)
		if !ok || resolver == nil {
			continue
		}
		key := fmt.Sprintf("%d:%d:%d", appID, cPort, sessID)
		sessMu.Lock()
		sess := sessions[key]
		if sess != nil {
			sess.lastActive = time.Now().UnixNano()
		}
		sessMu.Unlock()

		if sess == nil {
			sessMu.Lock()
			atLimit := len(sessions) >= maxAgentUDPSessions
			sessMu.Unlock()
			if atLimit {
				continue
			}
			targetAddr, rErr := resolver.ResolveLocalUDPTarget(ctx, appID, int(cPort))
			if rErr != nil || strings.TrimSpace(targetAddr) == "" {
				continue
			}
			raddr, aErr := net.ResolveUDPAddr("udp", targetAddr)
			if aErr != nil {
				continue
			}
			uc, dErr := net.DialUDP("udp", nil, raddr)
			if dErr != nil {
				continue
			}
			sess = &agentUDPSession{conn: uc, lastActive: time.Now().UnixNano()}
			sessMu.Lock()
			if existing := sessions[key]; existing != nil {
				_ = uc.Close()
				sess = existing
				sess.lastActive = time.Now().UnixNano()
			} else {
				sessions[key] = sess
				go pumpLocalUDPReply(ctx, conn, uc, appID, cPort, sessID, func() {
					sessMu.Lock()
					if cur := sessions[key]; cur == sess {
						delete(sessions, key)
					}
					sessMu.Unlock()
				})
			}
			sessMu.Unlock()
		}
		_, _ = sess.conn.Write(payload)
	}
}

func pumpLocalUDPReply(
	ctx context.Context,
	qConn *quic.Conn,
	localConn *net.UDPConn,
	appID int64,
	cPort uint16,
	sessID uint32,
	onClose func(),
) {
	defer func() {
		_ = localConn.Close()
		if onClose != nil {
			onClose()
		}
	}()
	buf := make([]byte, 2048)
	for {
		_ = localConn.SetReadDeadline(time.Now().Add(quicUDPIdleTimeout))
		n, err := localConn.Read(buf)
		if err != nil {
			return
		}
		if ctx.Err() != nil {
			return
		}
		replyFrame := EncodeUDPDatagramFrame(appID, cPort, sessID, buf[:n])
		if sendErr := qConn.SendDatagram(replyFrame); sendErr != nil {
			return
		}
	}
}

func generateEphemeralQuicTLSConfig() (*tls.Config, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	tmpl := x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "fndeck-quic-tunnel"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: priv}},
		NextProtos:   []string{quicUDPAlpn},
		MinVersion:   tls.VersionTLS13,
	}, nil
}
