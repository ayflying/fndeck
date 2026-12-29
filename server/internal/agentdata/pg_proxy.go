package agentdata

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/pbkdf2"

	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	"github.com/ayflying/fndeck/server/internal/tunnel"
)

const (
	// DefaultPGProxyListenAddr 为 Agent 本地 PG 原生线协议代理默认监听地址（设为空或 off 关闭）。
	DefaultPGProxyListenAddr = ":15432"

	pgProtocolV3     uint32 = 196608   // 3.0 (3 << 16)
	pgSSLRequestCode uint32 = 80877103 // 1234.5679
	pgCancelReqCode  uint32 = 80877102 // 1234.5678

	pgMaxStartupBytes = 64 * 1024
	pgMaxFrameBytes   = 64 * 1024 * 1024 // 单帧上限 64MB，防异常大包 OOM
	pgIdleTimeout     = 10 * time.Minute
	pgDialTimeout     = 5 * time.Second
	pgMaxConnsPerApp  = 10 // 与 PG 租户角色 CONNECTION LIMIT 10 保持一致
)

// startPGProxy 启动 Agent 本地 PG v3 原生线协议代理监听（默认端口冲突时自动向后顺延）。
func (s *Server) startPGProxy(ctx context.Context) error {
	addr := strings.TrimSpace(s.cfg.PGListenAddr)
	if isDisabledListenAddr(addr) {
		return nil
	}
	ln, err := listenTCPWithPortFallback(addr, 20)
	if err != nil {
		return err
	}
	port := tcpListenerPort(ln)
	if reqPort := ParseListenPort(addr); reqPort > 0 && port != reqPort {
		fmt.Fprintf(os.Stderr, "[agent-data-proxy] PG 代理端口 %d 已被占用，已自动顺延监听 :%d\n", reqPort, port)
	}
	s.mu.Lock()
	s.pgListener = ln
	s.pgPort = port
	s.mu.Unlock()

	go func() {
		for {
			conn, aErr := ln.Accept()
			if aErr != nil {
				if errors.Is(aErr, net.ErrClosed) || ctx.Err() != nil {
					return
				}
				continue
			}
			go s.handlePGConn(ctx, conn)
		}
	}()
	return nil
}

func (s *Server) handlePGConn(ctx context.Context, clientConn net.Conn) {
	defer clientConn.Close()
	if tc, ok := clientConn.(*net.TCPConn); ok {
		_ = tc.SetKeepAlive(true)
		_ = tc.SetKeepAlivePeriod(30 * time.Second)
	}
	_ = clientConn.SetDeadline(time.Now().Add(15 * time.Second))

	clientReader := bufio.NewReaderSize(clientConn, 16*1024)
	params, isCancel, err := pgReadClientStartup(clientReader, clientConn)
	if err != nil || isCancel {
		return
	}

	// 请求客户端发送明文密码（FNDECK_DATA_TOKEN），由 Agent 侧校验并代连底层真实 PG
	if err = pgWriteAuthCleartextRequest(clientConn); err != nil {
		return
	}
	msgType, payload, err := pgReadFrame(clientReader)
	if err != nil || msgType != 'p' {
		_ = pgWriteError(clientConn, "FATAL", "28P01", "缺少密码认证帧")
		return
	}
	password := strings.TrimRight(string(payload), "\x00")
	entry, ok := s.lookupAppByTokenPlain(password)
	if !ok {
		_ = pgWriteError(clientConn, "FATAL", "28P01", "PostgreSQL 代理认证失败：无效的 FNDECK_DATA_TOKEN")
		return
	}

	clientUser := strings.TrimSpace(params["user"])
	if entry.PgProxyUser != "" && clientUser != "" && clientUser != entry.PgProxyUser && clientUser != fmt.Sprintf("app_%d", entry.AppID) {
		_ = pgWriteError(clientConn, "FATAL", "28P01", "PostgreSQL 代理认证失败：用户名与应用身份不匹配")
		return
	}
	if !entry.EnablePostgres || strings.TrimSpace(entry.PgWriteDSN) == "" {
		_ = pgWriteError(clientConn, "FATAL", "3D000", "当前应用尚未开启内置 PostgreSQL 数据库")
		return
	}
	if entry.DataFrozen {
		_ = pgWriteError(clientConn, "FATAL", "57P03", migrationguard.MsgDataFrozen)
		return
	}
	if entry.BlockedStatus > 0 {
		msg := strings.TrimSpace(entry.BlockedMessage)
		if msg == "" {
			msg = "账户欠费或已达到数据库配额上限，请检查计费状态"
		}
		_ = pgWriteError(clientConn, "FATAL", "53300", msg)
		return
	}

	// 校验单应用代理连接上限
	if !s.canAcceptWireConn(entry.AppID, wireKindPG, pgMaxConnsPerApp) {
		_ = pgWriteError(clientConn, "FATAL", "53300", fmt.Sprintf("当前应用 PostgreSQL 代理连接数已达上限（%d），请复用连接池", pgMaxConnsPerApp))
		return
	}

	// 代表租户连接本机/同机房真实 PG（使用快照中低权限租户 DSN，真实密码永不进业务容器）
	backendConn, startupFrames, err := pgDialAndHandshakeBackend(ctx, entry.PgWriteDSN, entry.PgSchemaName, params["application_name"])
	if err != nil {
		_ = pgWriteError(clientConn, "FATAL", "08006", "连接底层 PostgreSQL 失败: "+err.Error())
		return
	}
	defer backendConn.Close()

	// 向客户端回写 AuthenticationOk 与后端启动元信息帧（ParameterStatus / BackendKeyData / ReadyForQuery）
	if err = pgWriteAuthOK(clientConn); err != nil {
		return
	}
	for _, frame := range startupFrames {
		if _, err = clientConn.Write(frame); err != nil {
			return
		}
	}

	// 清除握手短超时，进入双向帧透传并纳入活跃连接登记表（欠费/冻结/切流时秒级强断）
	_ = clientConn.SetDeadline(time.Time{})
	_ = backendConn.SetDeadline(time.Time{})
	connID := s.registerWireConn(entry.AppID, wireKindPG, entry.PgWriteDSN, clientConn, backendConn)
	defer s.unregisterWireConn(entry.AppID, connID)

	backendReader := bufio.NewReaderSize(backendConn, 16*1024)
	var wg sync.WaitGroup
	wg.Add(2)

	// 1. Client -> Backend：逐帧透传并在每次查询/执行前做实时冻结与欠费门禁校验
	go func() {
		defer wg.Done()
		defer backendConn.Close()
		for {
			_ = clientConn.SetReadDeadline(time.Now().Add(pgIdleTimeout))
			t, body, rErr := pgReadFrame(clientReader)
			if rErr != nil {
				return
			}
			if t == 'X' { // Terminate
				_ = pgWriteFrame(backendConn, t, body)
				return
			}
			if t == 'Q' || t == 'P' || t == 'E' || t == 'S' {
				if blockMsg, sqlState := s.checkLiveAppPGBlock(entry.AppID); blockMsg != "" {
					_ = pgWriteError(clientConn, "FATAL", sqlState, blockMsg)
					_ = clientConn.Close()
					return
				}
			}
			if wErr := pgWriteFrame(backendConn, t, body); wErr != nil {
				return
			}
		}
	}()

	// 2. Backend -> Client：逐帧透传并基于 DataRow / CommandComplete 精准计量 RU/WU
	go func() {
		defer wg.Done()
		defer clientConn.Close()
		var readBytes int64
		for {
			t, body, rErr := pgReadFrame(backendReader)
			if rErr != nil {
				return
			}
			if wErr := pgWriteFrame(clientConn, t, body); wErr != nil {
				return
			}
			switch t {
			case 'D': // DataRow
				readBytes += int64(len(body))
			case 'C': // CommandComplete
				tag := strings.TrimRight(string(body), "\x00")
				ru, wu := calcPGWireCommandUnits(tag, readBytes)
				s.recordUsage(entry.AppID, ru, wu)
				readBytes = 0
			case 'E', 'Z': // ErrorResponse / ReadyForQuery
				readBytes = 0
			}
		}
	}()

	wg.Wait()
}

// checkLiveAppPGBlock 在活跃长连接执行新语句前做内存态实时门禁检查（零 IO）。
func (s *Server) checkLiveAppPGBlock(appID int64) (msg, sqlState string) {
	s.mu.RLock()
	entry := s.appsByID[appID]
	s.mu.RUnlock()
	if entry == nil || !entry.EnablePostgres || strings.TrimSpace(entry.PgWriteDSN) == "" {
		return "应用 PostgreSQL 代理路由已变更或关闭，请重连", "57P01"
	}
	if entry.DataFrozen {
		return migrationguard.MsgDataFrozen, "57P03"
	}
	if entry.BlockedStatus > 0 {
		m := strings.TrimSpace(entry.BlockedMessage)
		if m == "" {
			m = "账户欠费或已达到数据库配额上限，请检查计费状态"
		}
		return m, "53300"
	}
	return "", ""
}

// calcPGWireCommandUnits 根据 PG 后端返回的 CommandComplete 标签与 DataRow 字节数精确换算 RU / WU。
func calcPGWireCommandUnits(tag string, readBytes int64) (ru, wu int64) {
	fields := strings.Fields(strings.ToUpper(strings.TrimSpace(tag)))
	if len(fields) == 0 {
		return 0, 0
	}
	verb := fields[0]
	switch verb {
	case "SELECT", "FETCH", "MOVE", "SHOW", "EXPLAIN":
		if readBytes <= 0 {
			readBytes = 1
		}
		return billing.CalcReadUnits(readBytes), 0
	case "INSERT", "UPDATE", "DELETE", "MERGE", "COPY":
		var rows int64 = 1
		if n, err := strconv.ParseInt(fields[len(fields)-1], 10, 64); err == nil && n > 0 {
			rows = n
		}
		// 单行按至少 1 WU（<=1KB），批量写按每行估算 128B 折算写入单位
		estBytes := rows * 128
		if estBytes < 1 {
			estBytes = 1
		}
		return 0, billing.CalcWriteUnits(estBytes)
	case "CREATE", "ALTER", "DROP", "TRUNCATE", "GRANT", "REVOKE", "COMMENT", "REINDEX", "VACUUM":
		return 0, 1
	default:
		// BEGIN / COMMIT / ROLLBACK / SET / RESET / DEALLOCATE / CLOSE / PREPARE 等控制语句不虚增计量
		return 0, 0
	}
}

// pgReadClientStartup 读取客户端 Startup 包，自动响应 SSLRequest('N') 并解析 kv 参数。
func pgReadClientStartup(r *bufio.Reader, w io.Writer) (map[string]string, bool, error) {
	for i := 0; i < 4; i++ {
		var hdr [8]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return nil, false, err
		}
		pktLen := binary.BigEndian.Uint32(hdr[0:4])
		code := binary.BigEndian.Uint32(hdr[4:8])
		if pktLen < 8 || pktLen > pgMaxStartupBytes {
			return nil, false, fmt.Errorf("非法的 PG Startup 包长度: %d", pktLen)
		}
		if code == pgSSLRequestCode {
			if _, err := w.Write([]byte{'N'}); err != nil {
				return nil, false, err
			}
			continue
		}
		if code == pgCancelReqCode {
			// 读取剩余 CancelRequest 字节（通常 8 字节：pid + secret）后直接结束
			if pktLen > 8 {
				_, _ = io.CopyN(io.Discard, r, int64(pktLen-8))
			}
			return nil, true, nil
		}
		if code != pgProtocolV3 {
			return nil, false, fmt.Errorf("不支持的 PG 协议版本: %d", code)
		}
		body := make([]byte, pktLen-8)
		if _, err := io.ReadFull(r, body); err != nil {
			return nil, false, err
		}
		params := make(map[string]string)
		parts := strings.Split(string(body), "\x00")
		for idx := 0; idx+1 < len(parts); idx += 2 {
			k := parts[idx]
			if k == "" {
				break
			}
			params[k] = parts[idx+1]
		}
		return params, false, nil
	}
	return nil, false, errors.New("PG 握手重试次数超限")
}

// pgDialAndHandshakeBackend 连接底层真实 PostgreSQL 并完成认证（兼容 Trust / Cleartext / MD5 / SCRAM-SHA-256）。
func pgDialAndHandshakeBackend(ctx context.Context, rawDSN, schemaName, appName string) (net.Conn, [][]byte, error) {
	u, err := url.Parse(strings.TrimSpace(rawDSN))
	if err != nil || u.Hostname() == "" {
		return nil, nil, errors.New("租户 PG 连接串无效")
	}
	port := u.Port()
	if port == "" {
		port = "5432"
	}
	user := ""
	pass := ""
	if u.User != nil {
		user = u.User.Username()
		pass, _ = u.User.Password()
	}
	dbName := strings.TrimPrefix(u.Path, "/")
	if dbName == "" {
		dbName = user
	}
	options := strings.TrimSpace(u.Query().Get("options"))
	if options == "" && strings.TrimSpace(schemaName) != "" {
		options = "-c search_path=" + strings.TrimSpace(schemaName)
	}

	dialer := net.Dialer{Timeout: pgDialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return nil, nil, err
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetKeepAlive(true)
		_ = tc.SetKeepAlivePeriod(30 * time.Second)
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	startupParams := [][2]string{
		{"user", user},
		{"database", dbName},
		{"client_encoding", "UTF8"},
	}
	if options != "" {
		startupParams = append(startupParams, [2]string{"options", options})
	}
	if strings.TrimSpace(appName) != "" {
		startupParams = append(startupParams, [2]string{"application_name", strings.TrimSpace(appName)})
	}
	if err = pgWriteStartupMessage(conn, startupParams); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}

	r := bufio.NewReaderSize(conn, 16*1024)
	var (
		startupFrames [][]byte
		scramState    *pgScramClient
	)
	for {
		t, body, rErr := pgReadFrame(r)
		if rErr != nil {
			_ = conn.Close()
			return nil, nil, rErr
		}
		switch t {
		case 'R': // Authentication
			if len(body) < 4 {
				_ = conn.Close()
				return nil, nil, errors.New("后端 PG 认证响应异常")
			}
			authType := binary.BigEndian.Uint32(body[0:4])
			switch authType {
			case 0: // AuthenticationOk
				// 继续读取 ParameterStatus / BackendKeyData 直到 ReadyForQuery
			case 3: // CleartextPassword
				if err = pgWriteFrame(conn, 'p', append([]byte(pass), 0)); err != nil {
					_ = conn.Close()
					return nil, nil, err
				}
			case 5: // MD5Password
				if len(body) < 8 {
					_ = conn.Close()
					return nil, nil, errors.New("后端 PG MD5 盐值长度不足")
				}
				md5Pass := pgComputeMD5Password(user, pass, body[4:8])
				if err = pgWriteFrame(conn, 'p', append([]byte(md5Pass), 0)); err != nil {
					_ = conn.Close()
					return nil, nil, err
				}
			case 10: // AuthenticationSASL
				mechs := strings.Split(string(body[4:]), "\x00")
				hasScram := false
				for _, m := range mechs {
					if m == "SCRAM-SHA-256" {
						hasScram = true
						break
					}
				}
				if !hasScram {
					_ = conn.Close()
					return nil, nil, errors.New("后端 PG 未提供 SCRAM-SHA-256 认证机制")
				}
				scramState, err = newPGScramClient(pass)
				if err != nil {
					_ = conn.Close()
					return nil, nil, err
				}
				clientFirst := scramState.clientFirstMessage()
				var saslInit []byte
				saslInit = append(saslInit, []byte("SCRAM-SHA-256\x00")...)
				var lbuf [4]byte
				binary.BigEndian.PutUint32(lbuf[:], uint32(len(clientFirst)))
				saslInit = append(saslInit, lbuf[:]...)
				saslInit = append(saslInit, []byte(clientFirst)...)
				if err = pgWriteFrame(conn, 'p', saslInit); err != nil {
					_ = conn.Close()
					return nil, nil, err
				}
			case 11: // AuthenticationSASLContinue
				if scramState == nil {
					_ = conn.Close()
					return nil, nil, errors.New("收到非预期的 SASLContinue")
				}
				clientFinal, sErr := scramState.processServerFirst(string(body[4:]))
				if sErr != nil {
					_ = conn.Close()
					return nil, nil, sErr
				}
				if err = pgWriteFrame(conn, 'p', []byte(clientFinal)); err != nil {
					_ = conn.Close()
					return nil, nil, err
				}
			case 12: // AuthenticationSASLFinal
				if scramState == nil {
					_ = conn.Close()
					return nil, nil, errors.New("收到非预期的 SASLFinal")
				}
				if sErr := scramState.verifyServerFinal(string(body[4:])); sErr != nil {
					_ = conn.Close()
					return nil, nil, sErr
				}
			default:
				_ = conn.Close()
				return nil, nil, fmt.Errorf("不支持的后端 PG 认证类型: %d", authType)
			}
		case 'E': // ErrorResponse
			msg := pgExtractErrorMessage(body)
			_ = conn.Close()
			return nil, nil, errors.New(msg)
		case 'S', 'K', 'N':
			startupFrames = append(startupFrames, pgBuildFrameBytes(t, body))
		case 'Z': // ReadyForQuery
			startupFrames = append(startupFrames, pgBuildFrameBytes(t, body))
			return conn, startupFrames, nil
		default:
			startupFrames = append(startupFrames, pgBuildFrameBytes(t, body))
		}
	}
}

func pgReadFrame(r *bufio.Reader) (byte, []byte, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	msgType := hdr[0]
	pktLen := binary.BigEndian.Uint32(hdr[1:5])
	if pktLen < 4 || pktLen > pgMaxFrameBytes {
		return 0, nil, fmt.Errorf("非法 PG 帧长度: %d", pktLen)
	}
	bodyLen := int(pktLen - 4)
	body := make([]byte, bodyLen)
	if bodyLen > 0 {
		if _, err := io.ReadFull(r, body); err != nil {
			return 0, nil, err
		}
	}
	return msgType, body, nil
}

func pgBuildFrameBytes(msgType byte, body []byte) []byte {
	frame := make([]byte, 5+len(body))
	frame[0] = msgType
	binary.BigEndian.PutUint32(frame[1:5], uint32(4+len(body)))
	copy(frame[5:], body)
	return frame
}

func pgWriteFrame(w io.Writer, msgType byte, body []byte) error {
	_, err := w.Write(pgBuildFrameBytes(msgType, body))
	return err
}

func pgWriteStartupMessage(w io.Writer, params [][2]string) error {
	var body []byte
	for _, kv := range params {
		body = append(body, []byte(kv[0])...)
		body = append(body, 0)
		body = append(body, []byte(kv[1])...)
		body = append(body, 0)
	}
	body = append(body, 0)
	frame := make([]byte, 8+len(body))
	binary.BigEndian.PutUint32(frame[0:4], uint32(8+len(body)))
	binary.BigEndian.PutUint32(frame[4:8], pgProtocolV3)
	copy(frame[8:], body)
	_, err := w.Write(frame)
	return err
}

func pgWriteAuthCleartextRequest(w io.Writer) error {
	var body [4]byte
	binary.BigEndian.PutUint32(body[:], 3)
	return pgWriteFrame(w, 'R', body[:])
}

func pgWriteAuthOK(w io.Writer) error {
	var body [4]byte
	binary.BigEndian.PutUint32(body[:], 0)
	return pgWriteFrame(w, 'R', body[:])
}

func pgWriteError(w io.Writer, severity, sqlState, message string) error {
	var body []byte
	body = append(body, 'S')
	body = append(body, []byte(severity)...)
	body = append(body, 0)
	body = append(body, 'V')
	body = append(body, []byte(severity)...)
	body = append(body, 0)
	body = append(body, 'C')
	body = append(body, []byte(sqlState)...)
	body = append(body, 0)
	body = append(body, 'M')
	body = append(body, []byte(message)...)
	body = append(body, 0)
	body = append(body, 0)
	return pgWriteFrame(w, 'E', body)
}

func pgExtractErrorMessage(body []byte) string {
	var msg, code string
	i := 0
	for i < len(body) {
		fieldType := body[i]
		i++
		if fieldType == 0 {
			break
		}
		end := i
		for end < len(body) && body[end] != 0 {
			end++
		}
		val := string(body[i:end])
		if fieldType == 'M' {
			msg = val
		} else if fieldType == 'C' {
			code = val
		}
		i = end + 1
	}
	if msg == "" {
		return "PostgreSQL 返回未知错误"
	}
	if code != "" {
		return fmt.Sprintf("%s (SQLSTATE %s)", msg, code)
	}
	return msg
}

func pgComputeMD5Password(user, password string, salt []byte) string {
	h1 := md5.Sum([]byte(password + user))
	h1Hex := hex.EncodeToString(h1[:])
	h2 := md5.Sum(append([]byte(h1Hex), salt...))
	return "md5" + hex.EncodeToString(h2[:])
}

// pgScramClient 实现标准 RFC 5802 / PostgreSQL SCRAM-SHA-256 客户端握手。
type pgScramClient struct {
	password        string
	clientNonce     string
	clientFirstBare string
	expectedServer  []byte
}

func newPGScramClient(password string) (*pgScramClient, error) {
	var raw [18]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	nonce := base64.StdEncoding.EncodeToString(raw[:])
	return &pgScramClient{
		password:        password,
		clientNonce:     nonce,
		clientFirstBare: "n=,r=" + nonce,
	}, nil
}

func (c *pgScramClient) clientFirstMessage() string {
	return "n,," + c.clientFirstBare
}

func (c *pgScramClient) processServerFirst(serverFirst string) (string, error) {
	var serverNonce, saltB64 string
	var iter int
	for _, part := range strings.Split(serverFirst, ",") {
		if strings.HasPrefix(part, "r=") {
			serverNonce = part[2:]
		} else if strings.HasPrefix(part, "s=") {
			saltB64 = part[2:]
		} else if strings.HasPrefix(part, "i=") {
			n, err := strconv.Atoi(part[2:])
			if err == nil {
				iter = n
			}
		}
	}
	if !strings.HasPrefix(serverNonce, c.clientNonce) || saltB64 == "" || iter <= 0 {
		return "", errors.New("SCRAM-SHA-256 服务端握手参数非法")
	}
	salt, err := base64.StdEncoding.DecodeString(saltB64)
	if err != nil {
		return "", err
	}

	saltedPassword := pbkdf2.Key([]byte(c.password), salt, iter, sha256.Size, sha256.New)
	clientKey := hmacSHA256(saltedPassword, []byte("Client Key"))
	storedKey := sha256.Sum256(clientKey)
	serverKey := hmacSHA256(saltedPassword, []byte("Server Key"))

	clientFinalWithoutProof := "c=biws,r=" + serverNonce
	authMsg := c.clientFirstBare + "," + serverFirst + "," + clientFinalWithoutProof
	clientSig := hmacSHA256(storedKey[:], []byte(authMsg))
	clientProof := make([]byte, len(clientKey))
	for i := range clientKey {
		clientProof[i] = clientKey[i] ^ clientSig[i]
	}
	c.expectedServer = hmacSHA256(serverKey, []byte(authMsg))

	return clientFinalWithoutProof + ",p=" + base64.StdEncoding.EncodeToString(clientProof), nil
}

func (c *pgScramClient) verifyServerFinal(serverFinal string) error {
	for _, part := range strings.Split(serverFinal, ",") {
		if strings.HasPrefix(part, "v=") {
			got, err := base64.StdEncoding.DecodeString(part[2:])
			if err != nil {
				return err
			}
			if !hmac.Equal(got, c.expectedServer) {
				return errors.New("SCRAM-SHA-256 服务端签名校验失败")
			}
			return nil
		}
	}
	return errors.New("SCRAM-SHA-256 服务端响应缺少签名")
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}

func isDisabledListenAddr(addr string) bool {
	a := strings.TrimSpace(addr)
	return a == "" || strings.EqualFold(a, "off") || strings.EqualFold(a, "none") || a == "0"
}

func tcpListenerPort(ln net.Listener) int {
	if ln == nil {
		return 0
	}
	if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok && tcpAddr != nil {
		return tcpAddr.Port
	}
	return 0
}

// PGProxyPort 返回当前实际监听的 PG 原生线协议代理端口（0 表示未启用）。
func (s *Server) PGProxyPort() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pgPort
}

func (s *Server) lookupAppByTokenPlain(plain string) (*tunnel.DataProxyAppEntry, bool) {
	plain = strings.TrimSpace(plain)
	if plain == "" {
		return nil, false
	}
	sum := sha256.Sum256([]byte(plain))
	hash := hex.EncodeToString(sum[:])

	s.mu.RLock()
	entry, ok := s.appsByToken[hash]
	s.mu.RUnlock()
	return entry, ok
}

// logAgentProxyStderr 统一输出数据代理后台错误日志，避免刷屏。
func logAgentProxyStderr(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
}
