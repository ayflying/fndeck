package agentdata

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/ayflying/fndeck/server/internal/service/billing"
	"github.com/ayflying/fndeck/server/internal/service/migrationguard"
	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

const (
	// DefaultRedisProxyListenAddr 为 Agent 本地 Redis 原生 RESP 协议代理默认监听地址（设为空或 off 关闭）。
	DefaultRedisProxyListenAddr = ":16379"

	redisIdleTimeout     = 10 * time.Minute
	redisMaxConnsPerApp  = 32
	redisMaxBulkBytes    = 8 * 1024 * 1024
	redisMaxArrayArgs    = 4096
	redisMaxMultiQueued  = 256
	redisExecTimeout     = 15 * time.Second
)

// RedisNativeKeyPrefix 返回指定应用在原生 Redis 协议代理下的租户键前缀（携带 Cluster Hash Tag `{app:<id>}`）。
// 与 HTTP KV 前缀 `fnd:kv:{app:<id>}:` 分离，避免原生数据结构与 KV JSON 封装互相覆盖。
func RedisNativeKeyPrefix(appID int64, dbIndex int) string {
	if dbIndex <= 0 {
		return fmt.Sprintf("fnd:r:{app:%d}:", appID)
	}
	return fmt.Sprintf("fnd:r:{app:%d}:db%d:", appID, dbIndex)
}

func redisPubSubPrefix(appID int64) string {
	return fmt.Sprintf("fnd:ch:{app:%d}:", appID)
}

// startRedisProxy 启动 Agent 本地 Redis 原生 RESP 协议代理监听（默认端口冲突时自动向后顺延）。
func (s *Server) startRedisProxy(ctx context.Context) error {
	addr := strings.TrimSpace(s.cfg.RedisListenAddr)
	if isDisabledListenAddr(addr) {
		return nil
	}
	ln, err := listenTCPWithPortFallback(addr, 20)
	if err != nil {
		return err
	}
	port := tcpListenerPort(ln)
	if reqPort := ParseListenPort(addr); reqPort > 0 && port != reqPort {
		logAgentProxyStderr("[agent-data-proxy] Redis 代理端口 %d 已被占用，已自动顺延监听 :%d", reqPort, port)
	}
	s.mu.Lock()
	s.redisListener = ln
	s.redisPort = port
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
			go s.handleRedisConn(ctx, conn)
		}
	}()
	return nil
}

// RedisProxyPort 返回当前实际监听的 Redis 原生 RESP 协议代理端口（0 表示未启用）。
func (s *Server) RedisProxyPort() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.redisPort
}

type queuedRedisCmd struct {
	upper        string
	rewritten    []any
	rawReqBytes  int64
	isWrite      bool
	stripKeyResp bool
}

type redisSession struct {
	srv         *Server
	conn        net.Conn
	r           *bufio.Reader
	w           *bufio.Writer
	wMu         sync.Mutex
	appID       int64
	authed      bool
	dbIndex     int
	connRegID   uint64
	inMulti     bool
	multiQueue  []queuedRedisCmd
}

func (rs *redisSession) flush() error {
	rs.wMu.Lock()
	defer rs.wMu.Unlock()
	return rs.w.Flush()
}

func (rs *redisSession) writeSimple(s string) error {
	rs.wMu.Lock()
	defer rs.wMu.Unlock()
	_, err := rs.w.WriteString("+" + s + "\r\n")
	if err != nil {
		return err
	}
	return rs.w.Flush()
}

func (rs *redisSession) writeError(msg string) error {
	clean := strings.ReplaceAll(strings.ReplaceAll(msg, "\r", " "), "\n", " ")
	rs.wMu.Lock()
	defer rs.wMu.Unlock()
	_, err := rs.w.WriteString("-" + clean + "\r\n")
	if err != nil {
		return err
	}
	return rs.w.Flush()
}

func (rs *redisSession) writeInt(n int64) error {
	rs.wMu.Lock()
	defer rs.wMu.Unlock()
	_, err := rs.w.WriteString(":" + strconv.FormatInt(n, 10) + "\r\n")
	if err != nil {
		return err
	}
	return rs.w.Flush()
}

func (rs *redisSession) writeRespValue(val any) (int64, error) {
	rs.wMu.Lock()
	defer rs.wMu.Unlock()
	n, err := encodeRESPValue(rs.w, val)
	if err != nil {
		return n, err
	}
	return n, rs.w.Flush()
}

func (s *Server) handleRedisConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetKeepAlive(true)
		_ = tc.SetKeepAlivePeriod(30 * time.Second)
	}

	rs := &redisSession{
		srv:  s,
		conn: conn,
		r:    bufio.NewReaderSize(conn, 16*1024),
		w:    bufio.NewWriterSize(conn, 16*1024),
	}
	defer func() {
		if rs.authed && rs.connRegID > 0 {
			s.unregisterWireConn(rs.appID, rs.connRegID)
		}
	}()

	for {
		_ = conn.SetReadDeadline(time.Now().Add(redisIdleTimeout))
		args, reqBytes, err := readRESPCommand(rs.r)
		if err != nil {
			return
		}
		if len(args) == 0 {
			continue
		}
		upper := strings.ToUpper(args[0])

		if upper == "QUIT" {
			_ = rs.writeSimple("OK")
			return
		}

		// 握手/元数据命令：在认证前后均可响应
		switch upper {
		case "HELLO":
			if !rs.handleHello(args) {
				return
			}
			continue
		case "AUTH":
			rs.handleAuth(args)
			continue
		case "CLIENT":
			rs.handleClientCmd(args)
			continue
		case "COMMAND":
			_, _ = rs.writeRespValue([]any{})
			continue
		}

		if !rs.authed {
			if upper == "PING" {
				if len(args) > 1 {
					_, _ = rs.writeRespValue(args[1])
				} else {
					_ = rs.writeSimple("PONG")
				}
				continue
			}
			_ = rs.writeError("NOAUTH Authentication required.")
			continue
		}

		// 每次业务命令前校验最新快照：欠费/冻结/路由移除即刻拦截并断开
		rc, blockErr := s.resolveLiveAppRedis(rs.appID)
		if blockErr != nil {
			_ = rs.writeError("ERR " + blockErr.Error())
			return
		}

		switch upper {
		case "PING":
			if len(args) > 1 {
				_, _ = rs.writeRespValue(args[1])
			} else {
				_ = rs.writeSimple("PONG")
			}
			continue
		case "ECHO":
			if len(args) != 2 {
				_ = rs.writeError("ERR wrong number of arguments for 'echo' command")
				continue
			}
			_, _ = rs.writeRespValue(args[1])
			continue
		case "SELECT":
			if len(args) != 2 {
				_ = rs.writeError("ERR wrong number of arguments for 'select' command")
				continue
			}
			idx, parseErr := strconv.Atoi(args[1])
			if parseErr != nil || idx < 0 || idx > 15 {
				_ = rs.writeError("ERR DB index is out of range (allowed 0..15)")
				continue
			}
			rs.dbIndex = idx
			_ = rs.writeSimple("OK")
			continue
		case "RESET":
			rs.inMulti = false
			rs.multiQueue = nil
			rs.dbIndex = 0
			_ = rs.writeSimple("RESET")
			continue
		case "READONLY", "READWRITE":
			_ = rs.writeSimple("OK")
			continue
		case "MULTI":
			if rs.inMulti {
				_ = rs.writeError("ERR MULTI calls can not be nested")
				continue
			}
			rs.inMulti = true
			rs.multiQueue = nil
			_ = rs.writeSimple("OK")
			continue
		case "DISCARD":
			if !rs.inMulti {
				_ = rs.writeError("ERR DISCARD without MULTI")
				continue
			}
			rs.inMulti = false
			rs.multiQueue = nil
			_ = rs.writeSimple("OK")
			continue
		case "EXEC":
			rs.handleExec(ctx, rc)
			continue
		case "SUBSCRIBE", "PSUBSCRIBE":
			if rs.inMulti {
				_ = rs.writeError("ERR SUBSCRIBE/PSUBSCRIBE cannot be used inside MULTI")
				continue
			}
			rs.handlePubSubMode(ctx, rc, upper, args[1:])
			return
		case "FLUSHDB":
			rs.handleScopedFlushDB(ctx, rc)
			continue
		case "DBSIZE":
			rs.handleScopedDBSize(ctx, rc)
			continue
		case "KEYS":
			rs.handleScopedKeys(ctx, rc, args)
			continue
		case "SCAN":
			rs.handleScopedScan(ctx, rc, args)
			continue
		}

		if isBlockedRedisCommand(upper, args) {
			_ = rs.writeError(fmt.Sprintf("ERR command '%s' is disabled in fndeck managed Redis", upper))
			continue
		}

		prefix := RedisNativeKeyPrefix(rs.appID, rs.dbIndex)
		rewritten, stripKeyResp, isWrite, rwErr := rewriteRedisCommand(upper, args, prefix, redisPubSubPrefix(rs.appID))
		if rwErr != nil {
			_ = rs.writeError("ERR " + rwErr.Error())
			continue
		}

		if rs.inMulti {
			if len(rs.multiQueue) >= redisMaxMultiQueued {
				_ = rs.writeError("ERR MULTI queue limit exceeded")
				continue
			}
			rs.multiQueue = append(rs.multiQueue, queuedRedisCmd{
				upper:        upper,
				rewritten:    rewritten,
				rawReqBytes:  reqBytes,
				isWrite:      isWrite,
				stripKeyResp: stripKeyResp,
			})
			_ = rs.writeSimple("QUEUED")
			continue
		}

		cmdCtx, cancel := context.WithTimeout(ctx, redisExecTimeout)
		res, execErr := rc.Do(cmdCtx, rewritten...).Result()
		cancel()
		if execErr != nil {
			if errors.Is(execErr, redis.Nil) {
				_, _ = rs.writeRespValue(nil)
				s.recordRedisCommandUsage(rs.appID, isWrite, reqBytes, 1)
			} else {
				_ = rs.writeError(formatRedisErr(execErr))
			}
			continue
		}
		if stripKeyResp {
			res = stripPrefixFromResp(res, prefix)
		}
		respBytes, wErr := rs.writeRespValue(res)
		if wErr != nil {
			return
		}
		s.recordRedisCommandUsage(rs.appID, isWrite, reqBytes, respBytes)
	}
}

func (rs *redisSession) handleHello(args []string) bool {
	// HELLO [protover [AUTH username password] [SETNAME clientname]]
	if len(args) >= 2 {
		protoVer, err := strconv.Atoi(args[1])
		if err != nil {
			_ = rs.writeError("ERR Protocol version is not an integer or out of range")
			return true
		}
		if protoVer != 2 {
			// 返回标准 NOPROTO，促使 RESP3 客户端（go-redis v9 / ioredis / redis-py）自动平滑降级至 RESP2
			_ = rs.writeError("NOPROTO sorry this protocol version is not supported")
			return true
		}
		for i := 2; i < len(args); i++ {
			kw := strings.ToUpper(args[i])
			if kw == "AUTH" && i+2 < len(args) {
				if !rs.authenticateToken(args[i+2]) {
					return true
				}
				i += 2
			} else if kw == "SETNAME" && i+1 < len(args) {
				i++
			}
		}
	}
	_, _ = rs.writeRespValue([]any{
		"server", "fndeck-redis-proxy",
		"version", "7.0.0",
		"proto", int64(2),
		"id", int64(1),
		"mode", "standalone",
		"role", "master",
		"modules", []any{},
	})
	return true
}

func (rs *redisSession) handleAuth(args []string) {
	var token string
	switch len(args) {
	case 2:
		token = args[1]
	case 3:
		token = args[2]
	default:
		_ = rs.writeError("ERR wrong number of arguments for 'auth' command")
		return
	}
	if rs.authenticateToken(token) {
		_ = rs.writeSimple("OK")
	}
}

func (rs *redisSession) authenticateToken(token string) bool {
	entry, ok := rs.srv.lookupAppByTokenPlain(token)
	if !ok {
		_ = rs.writeError("WRONGPASS invalid username-password pair or FNDECK_DATA_TOKEN")
		return false
	}
	if strings.TrimSpace(entry.RedisDSN) == "" {
		_ = rs.writeError("ERR 当前应用尚未绑定托管 Redis 数据节点")
		return false
	}
	if entry.DataFrozen {
		_ = rs.writeError("ERR " + migrationguard.MsgDataFrozen)
		return false
	}
	if entry.BlockedStatus > 0 {
		msg := strings.TrimSpace(entry.BlockedMessage)
		if msg == "" {
			msg = "账户欠费或已达到数据库配额上限，请检查计费状态"
		}
		_ = rs.writeError("ERR " + msg)
		return false
	}
	if rs.authed && rs.appID == entry.AppID {
		return true
	}
	if !rs.srv.canAcceptWireConn(entry.AppID, wireKindRedis, redisMaxConnsPerApp) {
		_ = rs.writeError(fmt.Sprintf("ERR 当前应用 Redis 代理连接数已达上限（%d）", redisMaxConnsPerApp))
		return false
	}
	if rs.authed && rs.connRegID > 0 {
		rs.srv.unregisterWireConn(rs.appID, rs.connRegID)
	}
	rs.appID = entry.AppID
	rs.authed = true
	rs.connRegID = rs.srv.registerWireConn(entry.AppID, wireKindRedis, entry.RedisDSN, rs.conn)
	return true
}

func (rs *redisSession) handleClientCmd(args []string) {
	if len(args) < 2 {
		_ = rs.writeError("ERR wrong number of arguments for 'client' command")
		return
	}
	sub := strings.ToUpper(args[1])
	switch sub {
	case "SETNAME", "SETINFO", "TRACKING", "NO-EVICT", "NO-TOUCH", "MAINT_NOTIFICATIONS":
		_ = rs.writeSimple("OK")
	case "ID":
		_ = rs.writeInt(1)
	case "GETNAME":
		_, _ = rs.writeRespValue(nil)
	default:
		_ = rs.writeError("ERR CLIENT subcommand is not supported in fndeck managed Redis")
	}
}

func (rs *redisSession) handleExec(ctx context.Context, rc redis.UniversalClient) {
	if !rs.inMulti {
		_ = rs.writeError("ERR EXEC without MULTI")
		return
	}
	queue := rs.multiQueue
	rs.inMulti = false
	rs.multiQueue = nil
	if len(queue) == 0 {
		_, _ = rs.writeRespValue([]any{})
		return
	}
	cmdCtx, cancel := context.WithTimeout(ctx, redisExecTimeout)
	defer cancel()

	pipe := rc.TxPipeline()
	cmds := make([]*redis.Cmd, len(queue))
	for i, q := range queue {
		cmds[i] = pipe.Do(cmdCtx, q.rewritten...)
	}
	_, execErr := pipe.Exec(cmdCtx)
	if execErr != nil && !errors.Is(execErr, redis.Nil) {
		// 若部分命令报错但事务返回了各子命令结果，依然逐条组装；否则返回整事务错误
		if len(cmds) == 0 {
			_ = rs.writeError(formatRedisErr(execErr))
			return
		}
	}
	prefix := RedisNativeKeyPrefix(rs.appID, rs.dbIndex)
	out := make([]any, len(cmds))
	for i, c := range cmds {
		v, cErr := c.Result()
		if errors.Is(cErr, redis.Nil) {
			out[i] = nil
		} else if cErr != nil {
			out[i] = respErrorValue(formatRedisErr(cErr))
		} else {
			if queue[i].stripKeyResp {
				v = stripPrefixFromResp(v, prefix)
			}
			out[i] = v
		}
		rs.srv.recordRedisCommandUsage(rs.appID, queue[i].isWrite, queue[i].rawReqBytes, 64)
	}
	_, _ = rs.writeRespValue(out)
}

func (rs *redisSession) handleScopedFlushDB(ctx context.Context, rc redis.UniversalClient) {
	cmdCtx, cancel := context.WithTimeout(ctx, redisExecTimeout)
	defer cancel()
	pat := RedisNativeKeyPrefix(rs.appID, rs.dbIndex) + "*"
	keys, err := redisclient.ScanAllKeys(cmdCtx, rc, pat)
	if err != nil {
		_ = rs.writeError("ERR 清理应用 Redis 键失败: " + err.Error())
		return
	}
	const batchSize = 200
	for i := 0; i < len(keys); i += batchSize {
		end := i + batchSize
		if end > len(keys) {
			end = len(keys)
		}
		if err = rc.Unlink(cmdCtx, keys[i:end]...).Err(); err != nil {
			_ = rs.writeError("ERR 批量清理应用 Redis 键失败: " + err.Error())
			return
		}
	}
	rs.srv.recordUsage(rs.appID, 0, billing.CalcWriteUnits(int64(maxInt(len(keys)*64, 1))))
	_ = rs.writeSimple("OK")
}

func (rs *redisSession) handleScopedDBSize(ctx context.Context, rc redis.UniversalClient) {
	cmdCtx, cancel := context.WithTimeout(ctx, redisExecTimeout)
	defer cancel()
	pat := RedisNativeKeyPrefix(rs.appID, rs.dbIndex) + "*"
	keys, err := redisclient.ScanKeys(cmdCtx, rc, pat, 5000, 100)
	if err != nil {
		_ = rs.writeError("ERR 统计应用 Redis 键数失败: " + err.Error())
		return
	}
	rs.srv.recordUsage(rs.appID, 1, 0)
	_ = rs.writeInt(int64(len(keys)))
}

func (rs *redisSession) handleScopedKeys(ctx context.Context, rc redis.UniversalClient, args []string) {
	if len(args) != 2 {
		_ = rs.writeError("ERR wrong number of arguments for 'keys' command")
		return
	}
	cmdCtx, cancel := context.WithTimeout(ctx, redisExecTimeout)
	defer cancel()
	prefix := RedisNativeKeyPrefix(rs.appID, rs.dbIndex)
	keys, err := redisclient.ScanKeys(cmdCtx, rc, prefix+args[1], 1000, 50)
	if err != nil {
		_ = rs.writeError("ERR " + err.Error())
		return
	}
	out := make([]any, 0, len(keys))
	for _, k := range keys {
		out = append(out, strings.TrimPrefix(k, prefix))
	}
	respBytes, _ := rs.writeRespValue(out)
	rs.srv.recordUsage(rs.appID, billing.CalcReadUnits(maxInt64(respBytes, 1)), 0)
}

func (rs *redisSession) handleScopedScan(ctx context.Context, rc redis.UniversalClient, args []string) {
	if len(args) < 2 {
		_ = rs.writeError("ERR wrong number of arguments for 'scan' command")
		return
	}
	matchPat := "*"
	limit := 100
	for i := 2; i < len(args); i++ {
		kw := strings.ToUpper(args[i])
		if kw == "MATCH" && i+1 < len(args) {
			matchPat = args[i+1]
			i++
		} else if kw == "COUNT" && i+1 < len(args) {
			if n, err := strconv.Atoi(args[i+1]); err == nil && n > 0 && n <= 1000 {
				limit = n
			}
			i++
		}
	}
	// 为兼容 Redis Cluster 跨分片扫描，统一用 ScanKeys 一次性返回本应用键集并游标归零
	cmdCtx, cancel := context.WithTimeout(ctx, redisExecTimeout)
	defer cancel()
	prefix := RedisNativeKeyPrefix(rs.appID, rs.dbIndex)
	keys, err := redisclient.ScanKeys(cmdCtx, rc, prefix+matchPat, limit, 50)
	if err != nil {
		_ = rs.writeError("ERR " + err.Error())
		return
	}
	outKeys := make([]any, 0, len(keys))
	for _, k := range keys {
		outKeys = append(outKeys, strings.TrimPrefix(k, prefix))
	}
	respBytes, _ := rs.writeRespValue([]any{"0", outKeys})
	rs.srv.recordUsage(rs.appID, billing.CalcReadUnits(maxInt64(respBytes, 1)), 0)
}

// handlePubSubMode 实现租户频道前缀隔离的 SUBSCRIBE / PSUBSCRIBE 模式。
func (rs *redisSession) handlePubSubMode(ctx context.Context, rc redis.UniversalClient, initialCmd string, initialTargets []string) {
	if len(initialTargets) == 0 {
		_ = rs.writeError("ERR wrong number of arguments for '" + strings.ToLower(initialCmd) + "' command")
		return
	}
	chPrefix := redisPubSubPrefix(rs.appID)
	prefixed := make([]string, len(initialTargets))
	for i, ch := range initialTargets {
		prefixed[i] = chPrefix + ch
	}

	var ps *redis.PubSub
	if initialCmd == "PSUBSCRIBE" {
		ps = rc.PSubscribe(ctx, prefixed...)
	} else {
		ps = rc.Subscribe(ctx, prefixed...)
	}
	defer ps.Close()

	// 发送订阅确认帧
	subCount := int64(0)
	ackKind := strings.ToLower(initialCmd)
	for _, ch := range initialTargets {
		subCount++
		if _, err := rs.writeRespValue([]any{ackKind, ch, subCount}); err != nil {
			return
		}
	}

	subCtx, cancelSub := context.WithCancel(ctx)
	defer cancelSub()

	// 后端消息推送至客户端
	go func() {
		defer cancelSub()
		ch := ps.Channel()
		for {
			select {
			case <-subCtx.Done():
				return
			case msg, ok := <-ch:
				if !ok {
					return
				}
				if _, bErr := rs.srv.resolveLiveAppRedis(rs.appID); bErr != nil {
					_ = rs.conn.Close()
					return
				}
				cleanCh := strings.TrimPrefix(msg.Channel, chPrefix)
				var frame []any
				if msg.Pattern != "" {
					cleanPat := strings.TrimPrefix(msg.Pattern, chPrefix)
					frame = []any{"pmessage", cleanPat, cleanCh, msg.Payload}
				} else {
					frame = []any{"message", cleanCh, msg.Payload}
				}
				respBytes, wErr := rs.writeRespValue(frame)
				if wErr != nil {
					return
				}
				rs.srv.recordUsage(rs.appID, billing.CalcReadUnits(maxInt64(respBytes, 1)), 0)
			}
		}
	}()

	// 客户端控制指令（支持追加订阅/退订/PING/QUIT）
	for {
		_ = rs.conn.SetReadDeadline(time.Now().Add(redisIdleTimeout))
		args, _, err := readRESPCommand(rs.r)
		if err != nil {
			return
		}
		if len(args) == 0 {
			continue
		}
		upper := strings.ToUpper(args[0])
		switch upper {
		case "QUIT":
			_ = rs.writeSimple("OK")
			return
		case "PING":
			msg := ""
			if len(args) > 1 {
				msg = args[1]
			}
			_, _ = rs.writeRespValue([]any{"pong", msg})
		case "SUBSCRIBE":
			for _, ch := range args[1:] {
				_ = ps.Subscribe(subCtx, chPrefix+ch)
				subCount++
				_, _ = rs.writeRespValue([]any{"subscribe", ch, subCount})
			}
		case "PSUBSCRIBE":
			for _, pat := range args[1:] {
				_ = ps.PSubscribe(subCtx, chPrefix+pat)
				subCount++
				_, _ = rs.writeRespValue([]any{"psubscribe", pat, subCount})
			}
		case "UNSUBSCRIBE":
			for _, ch := range args[1:] {
				_ = ps.Unsubscribe(subCtx, chPrefix+ch)
				if subCount > 0 {
					subCount--
				}
				_, _ = rs.writeRespValue([]any{"unsubscribe", ch, subCount})
			}
			if len(args) == 1 || subCount == 0 {
				return
			}
		case "PUNSUBSCRIBE":
			for _, pat := range args[1:] {
				_ = ps.PUnsubscribe(subCtx, chPrefix+pat)
				if subCount > 0 {
					subCount--
				}
				_, _ = rs.writeRespValue([]any{"punsubscribe", pat, subCount})
			}
			if len(args) == 1 || subCount == 0 {
				return
			}
		default:
			_ = rs.writeError("ERR Can't execute '" + strings.ToLower(upper) + "': only (P)SUBSCRIBE / (P)UNSUBSCRIBE / PING / QUIT are allowed in this context")
		}
	}
}

func (s *Server) resolveLiveAppRedis(appID int64) (redis.UniversalClient, error) {
	s.mu.RLock()
	entry := s.appsByID[appID]
	s.mu.RUnlock()
	if entry == nil || strings.TrimSpace(entry.RedisDSN) == "" {
		return nil, errors.New("应用 Redis 代理路由已变更或关闭，请重连")
	}
	if entry.DataFrozen {
		return nil, errors.New(migrationguard.MsgDataFrozen)
	}
	if entry.BlockedStatus > 0 {
		msg := strings.TrimSpace(entry.BlockedMessage)
		if msg == "" {
			msg = "账户欠费或已达到数据库配额上限，请检查计费状态"
		}
		return nil, errors.New(msg)
	}
	rc, err := s.pools.getRedis(entry.RedisDSN, entry.RedisMaster)
	if err != nil || rc == nil {
		return nil, errors.New("初始化本地 Redis 连接失败")
	}
	return rc, nil
}

func (s *Server) recordRedisCommandUsage(appID int64, isWrite bool, reqBytes, respBytes int64) {
	if isWrite {
		s.recordUsage(appID, 0, billing.CalcWriteUnits(maxInt64(reqBytes, 1)))
	} else {
		s.recordUsage(appID, billing.CalcReadUnits(maxInt64(respBytes, 1)), 0)
	}
}

func isBlockedRedisCommand(upper string, args []string) bool {
	switch upper {
	case "FLUSHALL", "CONFIG", "SHUTDOWN", "SLAVEOF", "REPLICAOF", "DEBUG",
		"SAVE", "BGSAVE", "BGREWRITEAOF", "ACL", "MODULE", "MIGRATE", "CLUSTER",
		"RESTORE", "DUMP", "MONITOR", "SYNC", "PSYNC", "FAILOVER", "SWAPDB",
		"LATENCY", "MEMORY", "OBJECT", "SLOWLOG", "INFO", "ROLE", "LASTSAVE", "WAIT":
		return true
	case "SCRIPT":
		if len(args) >= 2 {
			sub := strings.ToUpper(args[1])
			if sub == "FLUSH" || sub == "KILL" || sub == "DEBUG" {
				return true
			}
		}
	}
	return false
}

// rewriteRedisCommand 按命令语义精确重写全部键参数与频道参数，确保 100% 多租户隔离且同应用键落入同 Cluster 槽位。
func rewriteRedisCommand(upper string, args []string, keyPrefix, chPrefix string) (out []any, stripKeyResp bool, isWrite bool, err error) {
	out = make([]any, len(args))
	for i, a := range args {
		out[i] = a
	}

	prefixAt := func(idx int) {
		if idx >= 1 && idx < len(out) {
			out[idx] = keyPrefix + args[idx]
		}
	}

	switch upper {
	// 发布消息：按租户频道前缀隔离
	case "PUBLISH":
		if len(args) != 3 {
			return nil, false, true, errors.New("wrong number of arguments for 'publish' command")
		}
		out[1] = chPrefix + args[1]
		return out, false, true, nil

	// 无键只读命令
	case "TIME", "SCRIPT":
		return out, false, false, nil

	// 全参数均为键（读）
	case "MGET", "EXISTS", "SUNION", "SINTER", "SDIFF", "PFCOUNT":
		if len(args) < 2 {
			return nil, false, false, fmt.Errorf("wrong number of arguments for '%s' command", strings.ToLower(upper))
		}
		for i := 1; i < len(args); i++ {
			prefixAt(i)
		}
		return out, false, false, nil

	// 全参数均为键（写）
	case "DEL", "UNLINK", "TOUCH", "SUNIONSTORE", "SINTERSTORE", "SDIFFSTORE", "PFMERGE":
		if len(args) < 2 {
			return nil, false, true, fmt.Errorf("wrong number of arguments for '%s' command", strings.ToLower(upper))
		}
		for i := 1; i < len(args); i++ {
			prefixAt(i)
		}
		return out, false, true, nil

	// 键值交替：MSET / MSETNX k1 v1 k2 v2 ...
	case "MSET", "MSETNX":
		if len(args) < 3 || (len(args)-1)%2 != 0 {
			return nil, false, true, fmt.Errorf("wrong number of arguments for '%s' command", strings.ToLower(upper))
		}
		for i := 1; i < len(args); i += 2 {
			prefixAt(i)
		}
		return out, false, true, nil

	// 双键命令（写）
	case "RENAME", "RENAMENX", "COPY", "RPOPLPUSH", "LMOVE", "SMOVE", "ZRANGESTORE":
		if len(args) < 3 {
			return nil, false, true, fmt.Errorf("wrong number of arguments for '%s' command", strings.ToLower(upper))
		}
		prefixAt(1)
		prefixAt(2)
		return out, false, true, nil

	// 阻塞弹出：BLPOP / BRPOP key [key ...] timeout（返回值首元素为键名，需剥离租户前缀）
	case "BLPOP", "BRPOP":
		if len(args) < 3 {
			return nil, false, true, fmt.Errorf("wrong number of arguments for '%s' command", strings.ToLower(upper))
		}
		for i := 1; i < len(args)-1; i++ {
			prefixAt(i)
		}
		return out, true, true, nil

	// BITOP op destkey key [key ...]
	case "BITOP":
		if len(args) < 4 {
			return nil, false, true, errors.New("wrong number of arguments for 'bitop' command")
		}
		for i := 2; i < len(args); i++ {
			prefixAt(i)
		}
		return out, false, true, nil

	// ZUNIONSTORE / ZINTERSTORE / ZDIFFSTORE dest numkeys key [key ...] ...
	case "ZUNIONSTORE", "ZINTERSTORE", "ZDIFFSTORE":
		if len(args) < 4 {
			return nil, false, true, fmt.Errorf("wrong number of arguments for '%s' command", strings.ToLower(upper))
		}
		numKeys, pErr := strconv.Atoi(args[2])
		if pErr != nil || numKeys < 0 || 3+numKeys > len(args) {
			return nil, false, true, errors.New("invalid numkeys")
		}
		prefixAt(1)
		for i := 0; i < numKeys; i++ {
			prefixAt(3 + i)
		}
		return out, false, true, nil

	// ZUNION / ZINTER / ZDIFF numkeys key [key ...] ...
	case "ZUNION", "ZINTER", "ZDIFF":
		if len(args) < 3 {
			return nil, false, false, fmt.Errorf("wrong number of arguments for '%s' command", strings.ToLower(upper))
		}
		numKeys, pErr := strconv.Atoi(args[1])
		if pErr != nil || numKeys < 0 || 2+numKeys > len(args) {
			return nil, false, false, errors.New("invalid numkeys")
		}
		for i := 0; i < numKeys; i++ {
			prefixAt(2 + i)
		}
		return out, false, false, nil

	// EVAL / EVALSHA / EVAL_RO / EVALSHA_RO script numkeys key [key ...] arg [arg ...]
	case "EVAL", "EVALSHA", "EVAL_RO", "EVALSHA_RO":
		if len(args) < 3 {
			return nil, false, true, fmt.Errorf("wrong number of arguments for '%s' command", strings.ToLower(upper))
		}
		numKeys, pErr := strconv.Atoi(args[2])
		if pErr != nil || numKeys < 0 || 3+numKeys > len(args) {
			return nil, false, true, errors.New("invalid numkeys in EVAL")
		}
		for i := 0; i < numKeys; i++ {
			prefixAt(3 + i)
		}
		return out, false, upper == "EVAL" || upper == "EVALSHA", nil

	// XREAD [COUNT n] [BLOCK ms] STREAMS key [key ...] id [id ...]
	case "XREAD":
		streamsIdx := -1
		for i := 1; i < len(args); i++ {
			if strings.EqualFold(args[i], "STREAMS") {
				streamsIdx = i
				break
			}
		}
		if streamsIdx < 0 || streamsIdx+2 >= len(args) {
			return nil, false, false, errors.New("syntax error in XREAD")
		}
		tail := len(args) - (streamsIdx + 1)
		if tail%2 != 0 {
			return nil, false, false, errors.New("Unbalanced 'xread' list of streams")
		}
		half := tail / 2
		for i := 0; i < half; i++ {
			prefixAt(streamsIdx + 1 + i)
		}
		return out, true, false, nil

	// 单键只读命令
	case "GET", "STRLEN", "GETRANGE", "TTL", "PTTL", "TYPE",
		"HGET", "HMGET", "HGETALL", "HEXISTS", "HLEN", "HKEYS", "HVALS", "HSCAN", "HRANDFIELD",
		"LLEN", "LRANGE", "LINDEX", "LPOS",
		"SMEMBERS", "SISMEMBER", "SMISMEMBER", "SCARD", "SRANDMEMBER", "SSCAN",
		"ZSCORE", "ZRANK", "ZREVRANK", "ZRANGE", "ZREVRANGE", "ZRANGEBYSCORE", "ZREVRANGEBYSCORE", "ZRANGEBYLEX", "ZCARD", "ZCOUNT", "ZSCAN",
		"GETBIT", "BITCOUNT", "BITPOS",
		"GEODIST", "GEOPOS", "GEOHASH", "GEOSEARCH",
		"XLEN", "XRANGE", "XREVRANGE", "XPENDING":
		if len(args) < 2 {
			return nil, false, false, fmt.Errorf("wrong number of arguments for '%s' command", strings.ToLower(upper))
		}
		prefixAt(1)
		return out, false, false, nil

	// 单键写命令（涵盖 String / Hash / List / Set / ZSet / Bitmap / HLL / Geo / Stream）
	case "SET", "SETEX", "PSETEX", "SETNX", "GETSET", "GETDEL", "GETEX", "APPEND", "SETRANGE",
		"INCR", "DECR", "INCRBY", "DECRBY", "INCRBYFLOAT",
		"EXPIRE", "PEXPIRE", "EXPIREAT", "PEXPIREAT", "PERSIST",
		"HSET", "HMSET", "HDEL", "HINCRBY", "HINCRBYFLOAT", "HSETNX",
		"LPUSH", "RPUSH", "LPUSHX", "RPUSHX", "LPOP", "RPOP", "LSET", "LREM", "LTRIM", "LINSERT",
		"SADD", "SREM", "SPOP",
		"ZADD", "ZREM", "ZINCRBY", "ZREMRANGEBYRANK", "ZREMRANGEBYSCORE", "ZREMRANGEBYLEX", "ZPOPMIN", "ZPOPMAX",
		"SETBIT", "BITFIELD", "PFADD", "GEOADD",
		"XADD", "XDEL", "XTRIM", "XACK":
		if len(args) < 2 {
			return nil, false, true, fmt.Errorf("wrong number of arguments for '%s' command", strings.ToLower(upper))
		}
		prefixAt(1)
		return out, false, true, nil

	default:
		return nil, false, false, fmt.Errorf("unsupported command '%s' in fndeck managed Redis", upper)
	}
}

func stripPrefixFromResp(val any, prefix string) any {
	switch x := val.(type) {
	case string:
		return strings.TrimPrefix(x, prefix)
	case []any:
		cp := make([]any, len(x))
		for i, item := range x {
			cp[i] = stripPrefixFromResp(item, prefix)
		}
		return cp
	default:
		return val
	}
}

type respErrorValue string

// readRESPCommand 解析单条 RESP2 数组命令或内联文本命令（兼容 redis-cli 与全部主流驱动）。
func readRESPCommand(r *bufio.Reader) ([]string, int64, error) {
	line, err := readRESPLine(r)
	if err != nil {
		return nil, 0, err
	}
	if len(line) == 0 {
		return nil, 0, nil
	}
	totalBytes := int64(len(line) + 2)
	if line[0] != '*' {
		fields := strings.Fields(line)
		return fields, totalBytes, nil
	}
	argc, err := strconv.Atoi(line[1:])
	if err != nil || argc < 0 || argc > redisMaxArrayArgs {
		return nil, totalBytes, fmt.Errorf("非法的 RESP 数组长度: %s", line)
	}
	args := make([]string, 0, argc)
	for i := 0; i < argc; i++ {
		hdr, err := readRESPLine(r)
		if err != nil {
			return nil, totalBytes, err
		}
		totalBytes += int64(len(hdr) + 2)
		if len(hdr) == 0 || hdr[0] != '$' {
			return nil, totalBytes, fmt.Errorf("期望 RESP BulkString 头，实际=%q", hdr)
		}
		n, err := strconv.Atoi(hdr[1:])
		if err != nil || n < -1 || n > redisMaxBulkBytes {
			return nil, totalBytes, fmt.Errorf("非法的 RESP BulkString 长度: %s", hdr)
		}
		if n == -1 {
			args = append(args, "")
			continue
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, totalBytes, err
		}
		totalBytes += int64(len(buf))
		args = append(args, string(buf[:n]))
	}
	return args, totalBytes, nil
}

func readRESPLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func encodeRESPValue(w *bufio.Writer, val any) (int64, error) {
	switch x := val.(type) {
	case nil:
		n, err := w.WriteString("$-1\r\n")
		return int64(n), err
	case respErrorValue:
		clean := strings.ReplaceAll(strings.ReplaceAll(string(x), "\r", " "), "\n", " ")
		n, err := w.WriteString("-" + clean + "\r\n")
		return int64(n), err
	case string:
		var total int64
		n1, err := w.WriteString("$" + strconv.Itoa(len(x)) + "\r\n")
		total += int64(n1)
		if err != nil {
			return total, err
		}
		n2, err := w.WriteString(x + "\r\n")
		total += int64(n2)
		return total, err
	case []byte:
		var total int64
		n1, err := w.WriteString("$" + strconv.Itoa(len(x)) + "\r\n")
		total += int64(n1)
		if err != nil {
			return total, err
		}
		n2, err := w.Write(x)
		total += int64(n2)
		if err != nil {
			return total, err
		}
		n3, err := w.WriteString("\r\n")
		total += int64(n3)
		return total, err
	case int64:
		n, err := w.WriteString(":" + strconv.FormatInt(x, 10) + "\r\n")
		return int64(n), err
	case int:
		n, err := w.WriteString(":" + strconv.Itoa(x) + "\r\n")
		return int64(n), err
	case float64:
		s := strconv.FormatFloat(x, 'f', -1, 64)
		return encodeRESPValue(w, s)
	case bool:
		if x {
			n, err := w.WriteString(":1\r\n")
			return int64(n), err
		}
		n, err := w.WriteString(":0\r\n")
		return int64(n), err
	case []string:
		var total int64
		n1, err := w.WriteString("*" + strconv.Itoa(len(x)) + "\r\n")
		total += int64(n1)
		if err != nil {
			return total, err
		}
		for _, item := range x {
			ni, err := encodeRESPValue(w, item)
			total += ni
			if err != nil {
				return total, err
			}
		}
		return total, nil
	case []any:
		var total int64
		n1, err := w.WriteString("*" + strconv.Itoa(len(x)) + "\r\n")
		total += int64(n1)
		if err != nil {
			return total, err
		}
		for _, item := range x {
			ni, err := encodeRESPValue(w, item)
			total += ni
			if err != nil {
				return total, err
			}
		}
		return total, nil
	case map[any]any:
		var total int64
		n1, err := w.WriteString("*" + strconv.Itoa(len(x)*2) + "\r\n")
		total += int64(n1)
		if err != nil {
			return total, err
		}
		for k, v := range x {
			nk, err := encodeRESPValue(w, k)
			total += nk
			if err != nil {
				return total, err
			}
			nv, err := encodeRESPValue(w, v)
			total += nv
			if err != nil {
				return total, err
			}
		}
		return total, nil
	default:
		return encodeRESPValue(w, fmt.Sprint(x))
	}
}

func formatRedisErr(err error) string {
	msg := strings.TrimSpace(err.Error())
	if strings.HasPrefix(msg, "ERR ") || strings.HasPrefix(msg, "WRONGTYPE ") || strings.HasPrefix(msg, "NOSCRIPT ") {
		return msg
	}
	return "ERR " + msg
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
