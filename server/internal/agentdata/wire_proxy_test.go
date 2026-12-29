package agentdata

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"

	"github.com/ayflying/fndeck/server/internal/tunnel"
)

// startFakePGBackend 启动一个最小 PG v3 协议桩服务，用于在不依赖外部 PG 容器的离线环境下验证
// PG 代理的 SSLRequest 回退、密码校验、帧透明转发、RU/WU 精确计量与欠费强断连。
func startFakePGBackend(t *testing.T, expectedUser, expectedPass string) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("启动桩 PG 监听失败: %v", err)
	}
	done := make(chan struct{})
	go func() {
		for {
			conn, aErr := ln.Accept()
			if aErr != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				params, isCancel, err := pgReadClientStartup(r, c)
				if err != nil || isCancel {
					return
				}
				if params["user"] != expectedUser {
					_ = pgWriteError(c, "FATAL", "28P01", "bad user")
					return
				}
				_ = pgWriteAuthCleartextRequest(c)
				mt, payload, err := pgReadFrame(r)
				if err != nil || mt != 'p' || strings.TrimRight(string(payload), "\x00") != expectedPass {
					_ = pgWriteError(c, "FATAL", "28P01", "bad pass")
					return
				}
				_ = pgWriteAuthOK(c)
				_ = pgWriteFrame(c, 'S', append([]byte("server_version\x0019.0\x00"), []byte{}...))
				_ = pgWriteFrame(c, 'Z', []byte{'I'})

				for {
					tpe, body, rErr := pgReadFrame(r)
					if rErr != nil || tpe == 'X' {
						return
					}
					if tpe == 'Q' {
						sqlText := strings.ToUpper(strings.TrimSpace(strings.TrimRight(string(body), "\x00")))
						if strings.HasPrefix(sqlText, "SELECT") {
							// 构造 1 行 1 列 DataRow（长度 + 值 "42"）+ CommandComplete("SELECT 1") + ReadyForQuery
							row := []byte{0, 1, 0, 0, 0, 2, '4', '2'}
							_ = pgWriteFrame(c, 'D', row)
							_ = pgWriteFrame(c, 'C', []byte("SELECT 1\x00"))
							_ = pgWriteFrame(c, 'Z', []byte{'I'})
						} else if strings.HasPrefix(sqlText, "INSERT") {
							_ = pgWriteFrame(c, 'C', []byte("INSERT 0 1\x00"))
							_ = pgWriteFrame(c, 'Z', []byte{'I'})
						} else {
							_ = pgWriteFrame(c, 'C', []byte("BEGIN\x00"))
							_ = pgWriteFrame(c, 'Z', []byte{'T'})
						}
					}
				}
			}(conn)
		}
	}()
	return fmt.Sprintf("postgres://%s:%s@%s/testdb?sslmode=disable", expectedUser, expectedPass, ln.Addr().String()), func() {
		close(done)
		_ = ln.Close()
	}
}

func TestPGWireProxyAuthRelayMeterAndInstantKick(t *testing.T) {
	backendDSN, stopBackend := startFakePGBackend(t, "fnd_app_1_88", "real_backend_pg_secret")
	defer stopBackend()

	srv := New(Config{
		ListenAddr:      "off",
		PGListenAddr:    "127.0.0.1:0",
		RedisListenAddr: "off",
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("启动 PG 线协议代理失败: %v", err)
	}
	defer func() { _ = srv.Stop(context.Background()) }()
	if srv.PGProxyPort() <= 0 {
		t.Fatalf("PG 代理端口未监听")
	}

	proxyToken := "fndat_pg_wire_proxy_token"
	_ = srv.HandleSyncDataProxy(ctx, tunnel.DataProxySnapshot{
		Version: 1,
		Apps: []tunnel.DataProxyAppEntry{
			{
				AppID:          88,
				WorkspaceID:    1,
				DataTokenHash:  sha256Hex(proxyToken),
				EnablePostgres: true,
				PgProxyUser:    "fnd_app_1_88",
				PgSchemaName:   "app_1_88",
				PgWriteDSN:     backendDSN,
			},
		},
	})

	proxyAddr := fmt.Sprintf("127.0.0.1:%d", srv.PGProxyPort())

	// 1. 校验错误令牌必须拒绝（28P01）
	badConn, err := net.DialTimeout("tcp", proxyAddr, 3*time.Second)
	if err != nil {
		t.Fatalf("拨号 PG 代理失败: %v", err)
	}
	_ = pgWriteStartupMessage(badConn, [][2]string{{"user", "fnd_app_1_88"}, {"database", "app_1_88"}})
	badR := bufio.NewReader(badConn)
	mt, _, err := pgReadFrame(badR)
	if err != nil || mt != 'R' {
		t.Fatalf("期望收到密码请求帧 R，实际=%c err=%v", mt, err)
	}
	_ = pgWriteFrame(badConn, 'p', append([]byte("wrong_token"), 0))
	mt, _, err = pgReadFrame(badR)
	if err != nil || mt != 'E' {
		t.Fatalf("错误令牌应收到 PG ErrorResponse E，实际=%c err=%v", mt, err)
	}
	_ = badConn.Close()

	// 2. 校验 SSLRequest('N') 回退 + 正常登录 + SELECT / INSERT 透传与精确 RU/WU 计量
	conn, err := net.DialTimeout("tcp", proxyAddr, 3*time.Second)
	if err != nil {
		t.Fatalf("拨号 PG 代理失败: %v", err)
	}
	defer conn.Close()

	// 先发送 SSLRequest，应收到单字节 'N'
	var sslReq [8]byte
	binary.BigEndian.PutUint32(sslReq[0:4], 8)
	binary.BigEndian.PutUint32(sslReq[4:8], pgSSLRequestCode)
	_, _ = conn.Write(sslReq[:])
	r := bufio.NewReader(conn)
	sslResp, err := r.ReadByte()
	if err != nil || sslResp != 'N' {
		t.Fatalf("SSLRequest 应回退 'N'，实际=%q err=%v", sslResp, err)
	}

	_ = pgWriteStartupMessage(conn, [][2]string{{"user", "fnd_app_1_88"}, {"database", "app_1_88"}})
	if mt, _, err = pgReadFrame(r); err != nil || mt != 'R' {
		t.Fatalf("期望密码认证请求，got=%c err=%v", mt, err)
	}
	_ = pgWriteFrame(conn, 'p', append([]byte(proxyToken), 0))
	// 读取至 ReadyForQuery ('Z')
	for {
		mt, _, err = pgReadFrame(r)
		if err != nil {
			t.Fatalf("PG 代理握手失败: %v", err)
		}
		if mt == 'Z' {
			break
		}
	}

	// 执行 SELECT -> 计入 RU
	_ = pgWriteFrame(conn, 'Q', []byte("SELECT 42\x00"))
	gotDataRow := false
	for {
		mt, _, err = pgReadFrame(r)
		if err != nil {
			t.Fatalf("读取 SELECT 响应失败: %v", err)
		}
		if mt == 'D' {
			gotDataRow = true
		}
		if mt == 'Z' {
			break
		}
	}
	if !gotDataRow {
		t.Fatalf("未收到 SELECT DataRow")
	}

	// 执行 INSERT -> 计入 WU
	_ = pgWriteFrame(conn, 'Q', []byte("INSERT INTO t VALUES (1)\x00"))
	for {
		mt, _, err = pgReadFrame(r)
		if err != nil {
			t.Fatalf("读取 INSERT 响应失败: %v", err)
		}
		if mt == 'Z' {
			break
		}
	}

	// 等待异步计量落桶后核验心跳增量
	time.Sleep(50 * time.Millisecond)
	hb := srv.CollectDataProxyHeartbeat()
	if hb.PGPort != srv.PGProxyPort() || len(hb.Deltas) != 1 || hb.Deltas[0].RU < 1 || hb.Deltas[0].WU < 1 {
		t.Fatalf("PG 代理计量增量异常: %+v", hb)
	}

	// 3. 同步欠费拦截态（BlockedStatus=402），活跃连接应被立即强制踢断
	_ = srv.HandleSyncDataProxy(ctx, tunnel.DataProxySnapshot{
		Version: 2,
		Apps: []tunnel.DataProxyAppEntry{
			{
				AppID:          88,
				WorkspaceID:    1,
				DataTokenHash:  sha256Hex(proxyToken),
				EnablePostgres: true,
				PgProxyUser:    "fnd_app_1_88",
				PgSchemaName:   "app_1_88",
				PgWriteDSN:     backendDSN,
				BlockedStatus:  http.StatusPaymentRequired,
				BlockedMessage: "账户余额不足",
			},
		},
	})
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, _, rErr := pgReadFrame(r)
	if rErr == nil {
		t.Fatalf("欠费下发后，已有 PG 代理长连接应被主动踢断")
	}
}

func TestRedisCommandRewriteAndIsolation(t *testing.T) {
	prefix := RedisNativeKeyPrefix(42, 0)
	chPrefix := redisPubSubPrefix(42)
	if prefix != "fnd:r:{app:42}:" {
		t.Fatalf("原生 Redis 前缀应包含 Cluster Hash Tag，实际=%q", prefix)
	}

	// 1. 单键写
	rw, _, isWrite, err := rewriteRedisCommand("SET", []string{"SET", "user:1", "alice", "EX", "60"}, prefix, chPrefix)
	if err != nil || !isWrite || rw[1] != "fnd:r:{app:42}:user:1" || rw[2] != "alice" {
		t.Fatalf("SET 重写异常: rw=%v isWrite=%v err=%v", rw, isWrite, err)
	}

	// 2. MSET 键值交替
	rw, _, isWrite, err = rewriteRedisCommand("MSET", []string{"MSET", "k1", "v1", "k2", "v2"}, prefix, chPrefix)
	if err != nil || !isWrite || rw[1] != "fnd:r:{app:42}:k1" || rw[2] != "v1" || rw[3] != "fnd:r:{app:42}:k2" {
		t.Fatalf("MSET 重写异常: rw=%v err=%v", rw, err)
	}

	// 3. EVAL numkeys 精确重写
	rw, _, isWrite, err = rewriteRedisCommand("EVAL", []string{"EVAL", "return redis.call('get', KEYS[1])", "2", "a", "b", "arg1"}, prefix, chPrefix)
	if err != nil || !isWrite || rw[3] != "fnd:r:{app:42}:a" || rw[4] != "fnd:r:{app:42}:b" || rw[5] != "arg1" {
		t.Fatalf("EVAL 重写异常: rw=%v err=%v", rw, err)
	}

	// 4. PUBLISH 频道隔离
	rw, _, isWrite, err = rewriteRedisCommand("PUBLISH", []string{"PUBLISH", "room:1", "hello"}, prefix, chPrefix)
	if err != nil || !isWrite || rw[1] != "fnd:ch:{app:42}:room:1" || rw[2] != "hello" {
		t.Fatalf("PUBLISH 重写异常: rw=%v err=%v", rw, err)
	}

	// 5. 高危管理命令必须拦截
	for _, cmd := range []string{"FLUSHALL", "CONFIG", "ACL", "SHUTDOWN", "CLUSTER", "MODULE"} {
		if !isBlockedRedisCommand(cmd, []string{cmd}) {
			t.Fatalf("高危命令 %s 必须被禁用", cmd)
		}
	}
}

func TestRedisWireProxyHandshakeWithoutBackend(t *testing.T) {
	srv := New(Config{
		ListenAddr:      "off",
		PGListenAddr:    "off",
		RedisListenAddr: "127.0.0.1:0",
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("启动 Redis 线协议代理失败: %v", err)
	}
	defer func() { _ = srv.Stop(context.Background()) }()

	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", srv.RedisProxyPort()), 3*time.Second)
	if err != nil {
		t.Fatalf("连接 Redis 代理失败: %v", err)
	}
	defer conn.Close()
	r := bufio.NewReader(conn)

	// 1. 未认证直接 GET 应返回 NOAUTH
	_, _ = conn.Write([]byte("*2\r\n$3\r\nGET\r\n$1\r\na\r\n"))
	line, _ := r.ReadString('\n')
	if !strings.HasPrefix(line, "-NOAUTH") {
		t.Fatalf("未认证应返回 -NOAUTH，实际=%q", line)
	}

	// 2. HELLO 3 应返回 -NOPROTO 触发客户端平滑降级 RESP2
	_, _ = conn.Write([]byte("*2\r\n$5\r\nHELLO\r\n$1\r\n3\r\n"))
	line, _ = r.ReadString('\n')
	if !strings.HasPrefix(line, "-NOPROTO") {
		t.Fatalf("HELLO 3 应返回 -NOPROTO，实际=%q", line)
	}

	// 3. 错误密码 AUTH 应返回 -WRONGPASS
	_, _ = conn.Write([]byte("*2\r\n$4\r\nAUTH\r\n$3\r\nbad\r\n"))
	line, _ = r.ReadString('\n')
	if !strings.HasPrefix(line, "-WRONGPASS") {
		t.Fatalf("错误令牌应返回 -WRONGPASS，实际=%q", line)
	}
}

func TestListenTCPWithPortFallback(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("预占测试端口失败: %v", err)
	}
	defer occupied.Close()

	basePort := tcpListenerPort(occupied)
	ln, err := listenTCPWithPortFallback(fmt.Sprintf("127.0.0.1:%d", basePort), 10)
	if err != nil {
		t.Fatalf("端口冲突时应自动顺延绑定相邻端口，err=%v", err)
	}
	defer ln.Close()
	gotPort := tcpListenerPort(ln)
	if gotPort <= basePort || gotPort > basePort+10 {
		t.Fatalf("顺延端口超出预期范围：base=%d got=%d", basePort, gotPort)
	}
}

// TestPGAndRedisWireProxyRealIntegration 在 CI 或本地提供 FNDECK_DB_DSN / FNDECK_REDIS_URL 时，
// 使用真实 lib/pq（含 PG 19 SCRAM-SHA-256 握手）与真实 go-redis/v9 客户端执行端到端回归测试。
func TestPGAndRedisWireProxyRealIntegration(t *testing.T) {
	realPG := strings.TrimSpace(os.Getenv("FNDECK_DB_DSN"))
	realRedis := strings.TrimSpace(os.Getenv("FNDECK_REDIS_URL"))
	if realPG == "" && realRedis == "" {
		t.Skip("未设置 FNDECK_DB_DSN / FNDECK_REDIS_URL，跳过真实 PG/Redis 线协议代理端到端测试")
	}

	srv := New(Config{
		ListenAddr:      "off",
		PGListenAddr:    "127.0.0.1:0",
		RedisListenAddr: "127.0.0.1:0",
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("启动线协议代理失败: %v", err)
	}
	defer func() { _ = srv.Stop(context.Background()) }()

	tok1 := "fndat_real_wire_app1"
	tok2 := "fndat_real_wire_app2"
	_ = srv.HandleSyncDataProxy(ctx, tunnel.DataProxySnapshot{
		Version: 1,
		Apps: []tunnel.DataProxyAppEntry{
			{
				AppID:          701,
				WorkspaceID:    1,
				DataTokenHash:  sha256Hex(tok1),
				EnablePostgres: realPG != "",
				PgProxyUser:    "fnd_app_1_701",
				PgSchemaName:   "public",
				PgWriteDSN:     realPG,
				RedisMode:      "standalone",
				RedisDSN:       realRedis,
			},
			{
				AppID:         702,
				WorkspaceID:   1,
				DataTokenHash: sha256Hex(tok2),
				RedisMode:     "standalone",
				RedisDSN:      realRedis,
			},
		},
	})

	if realPG != "" {
		proxyDSN := fmt.Sprintf("postgres://fnd_app_1_701:%s@127.0.0.1:%d/public?sslmode=disable", tok1, srv.PGProxyPort())
		db, err := sql.Open("postgres", proxyDSN)
		if err != nil {
			t.Fatalf("打开真实 PG 代理连接失败: %v", err)
		}
		defer db.Close()
		var got int
		if err = db.QueryRowContext(ctx, "SELECT $1::int + 1", 41).Scan(&got); err != nil || got != 42 {
			t.Fatalf("经 Agent PG 线协议代理执行真实 SQL 失败: got=%d err=%v", got, err)
		}
	}

	if realRedis != "" {
		rc1 := redis.NewClient(&redis.Options{
			Addr:     fmt.Sprintf("127.0.0.1:%d", srv.RedisProxyPort()),
			Password: tok1,
			DB:       0,
		})
		defer rc1.Close()
		rc2 := redis.NewClient(&redis.Options{
			Addr:     fmt.Sprintf("127.0.0.1:%d", srv.RedisProxyPort()),
			Password: tok2,
			DB:       0,
		})
		defer rc2.Close()

		if err := rc1.Set(ctx, "greeting", "hello-701", 30*time.Second).Err(); err != nil {
			t.Fatalf("go-redis SET 经 Agent 代理失败: %v", err)
		}
		v1, err := rc1.Get(ctx, "greeting").Result()
		if err != nil || v1 != "hello-701" {
			t.Fatalf("go-redis GET 异常: val=%q err=%v", v1, err)
		}
		// 严格验证跨应用租户隔离：App 702 绝不能读到 App 701 的同名键
		if _, err = rc2.Get(ctx, "greeting").Result(); err != redis.Nil {
			t.Fatalf("租户隔离失效：App 702 读到了 App 701 的键 err=%v", err)
		}
		// Hash + 事务 MULTI/EXEC 验证
		pipe := rc1.TxPipeline()
		pipe.HSet(ctx, "room:1", "status", "playing", "players", 4)
		pipe.Incr(ctx, "counter")
		if _, err = pipe.Exec(ctx); err != nil {
			t.Fatalf("go-redis MULTI/EXEC 经 Agent 代理失败: %v", err)
		}
		if st, err := rc1.HGet(ctx, "room:1", "status").Result(); err != nil || st != "playing" {
			t.Fatalf("HGET 异常: val=%q err=%v", st, err)
		}
		// 清理测试键（仅清理本应用前缀）
		if err = rc1.FlushDB(ctx).Err(); err != nil {
			t.Fatalf("租户隔离 FLUSHDB 失败: %v", err)
		}
	}

	hb := srv.CollectDataProxyHeartbeat()
	if len(hb.Deltas) == 0 {
		t.Fatalf("真实 PG/Redis 代理调用后应产生精确 RU/WU 增量")
	}
}
