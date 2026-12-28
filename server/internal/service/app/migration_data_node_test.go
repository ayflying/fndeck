package app

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestShouldRefreshDirectEnvOnDataMigration(t *testing.T) {
	// 开启 PG 直连且已有活跃版本时，无论应用当前是否处于休眠态，迁移 PG 后都必须刷新容器 DATABASE_URL 与出网放行规则
	if !shouldRefreshDirectEnvOnDataMigration(true, 171, true) {
		t.Fatalf("PG 迁移且允许直连时必须刷新容器环境")
	}
	// 仅迁移 Redis 或未开启 PG 直连或尚未发版时无需刷新容器
	if shouldRefreshDirectEnvOnDataMigration(false, 171, true) {
		t.Fatalf("未迁移 PG 时不应触发 PG 直连环境刷新")
	}
	if shouldRefreshDirectEnvOnDataMigration(true, 0, true) {
		t.Fatalf("尚未发布活跃版本的应用无需刷新容器")
	}
	if shouldRefreshDirectEnvOnDataMigration(true, 171, false) {
		t.Fatalf("未开启 PG 直连（纯 HTTP SQL 代理）无需刷新容器")
	}
}

// miniKVRedis 提供仅用于单元测试的内存 RESP2 轻量服务，覆盖 SCAN 多页分页、GET、PTTL、SET(PX)、UNLINK。
type miniKVEntry struct {
	val      string
	expireAt time.Time
}

type miniKVRedis struct {
	ln   net.Listener
	mu   sync.Mutex
	data map[string]miniKVEntry
}

func startMiniKVRedis(t *testing.T) (*miniKVRedis, *redis.Client) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mini redis: %v", err)
	}
	srv := &miniKVRedis{
		ln:   ln,
		data: make(map[string]miniKVEntry),
	}
	go srv.serve()
	cli := redis.NewClient(&redis.Options{
		Addr:     ln.Addr().String(),
		Protocol: 2,
	})
	t.Cleanup(func() {
		_ = cli.Close()
		_ = ln.Close()
	})
	return srv, cli
}

func (s *miniKVRedis) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handleConn(conn)
	}
}

func (s *miniKVRedis) handleConn(conn net.Conn) {
	defer conn.Close()
	br := bufio.NewReader(conn)
	bw := bufio.NewWriter(conn)
	for {
		args, err := readRESPArray(br)
		if err != nil {
			return
		}
		if len(args) == 0 {
			continue
		}
		cmd := strings.ToUpper(args[0])
		switch cmd {
		case "CLIENT", "PING":
			_, _ = bw.WriteString("+OK\r\n")
		case "SET":
			if len(args) < 3 {
				_, _ = bw.WriteString("-ERR syntax\r\n")
				break
			}
			ent := miniKVEntry{val: args[2]}
			for i := 3; i+1 < len(args); i += 2 {
				opt := strings.ToUpper(args[i])
				n, _ := strconv.ParseInt(args[i+1], 10, 64)
				if opt == "PX" && n > 0 {
					ent.expireAt = time.Now().Add(time.Duration(n) * time.Millisecond)
				} else if opt == "EX" && n > 0 {
					ent.expireAt = time.Now().Add(time.Duration(n) * time.Second)
				}
			}
			s.mu.Lock()
			s.data[args[1]] = ent
			s.mu.Unlock()
			_, _ = bw.WriteString("+OK\r\n")
		case "GET":
			s.mu.Lock()
			ent, ok := s.getLocked(args[1])
			s.mu.Unlock()
			if !ok {
				_, _ = bw.WriteString("$-1\r\n")
			} else {
				_, _ = fmt.Fprintf(bw, "$%d\r\n%s\r\n", len(ent.val), ent.val)
			}
		case "PTTL":
			s.mu.Lock()
			ent, ok := s.getLocked(args[1])
			s.mu.Unlock()
			if !ok {
				_, _ = bw.WriteString(":-2\r\n")
			} else if ent.expireAt.IsZero() {
				_, _ = bw.WriteString(":-1\r\n")
			} else {
				ms := time.Until(ent.expireAt).Milliseconds()
				if ms <= 0 {
					_, _ = bw.WriteString(":-2\r\n")
				} else {
					_, _ = fmt.Fprintf(bw, ":%d\r\n", ms)
				}
			}
		case "UNLINK", "DEL":
			removed := 0
			s.mu.Lock()
			for _, k := range args[1:] {
				if _, ok := s.data[k]; ok {
					delete(s.data, k)
					removed++
				}
			}
			s.mu.Unlock()
			_, _ = fmt.Fprintf(bw, ":%d\r\n", removed)
		case "SCAN":
			cursor, _ := strconv.Atoi(args[1])
			pattern := "*"
			for i := 2; i+1 < len(args); i += 2 {
				if strings.EqualFold(args[i], "MATCH") {
					pattern = args[i+1]
				}
			}
			s.mu.Lock()
			var matched []string
			for k := range s.data {
				if _, ok := s.getLocked(k); !ok {
					continue
				}
				if ok, _ := path.Match(pattern, k); ok {
					matched = append(matched, k)
				}
			}
			s.mu.Unlock()
			sort.Strings(matched)
			// 刻意按每页 2 个键分页，验证 ScanAllKeys 多轮游标推进与零遗漏
			const pageSize = 2
			start := cursor
			if start < 0 || start > len(matched) {
				start = len(matched)
			}
			end := start + pageSize
			nextCursor := end
			if end >= len(matched) {
				end = len(matched)
				nextCursor = 0
			}
			page := matched[start:end]
			_, _ = fmt.Fprintf(bw, "*2\r\n$%d\r\n%d\r\n*%d\r\n", len(strconv.Itoa(nextCursor)), nextCursor, len(page))
			for _, k := range page {
				_, _ = fmt.Fprintf(bw, "$%d\r\n%s\r\n", len(k), k)
			}
		default:
			_, _ = fmt.Fprintf(bw, "-ERR unknown command %s\r\n", cmd)
		}
		if err = bw.Flush(); err != nil {
			return
		}
	}
}

func (s *miniKVRedis) getLocked(k string) (miniKVEntry, bool) {
	ent, ok := s.data[k]
	if !ok {
		return miniKVEntry{}, false
	}
	if !ent.expireAt.IsZero() && !time.Now().Before(ent.expireAt) {
		delete(s.data, k)
		return miniKVEntry{}, false
	}
	return ent, true
}

func readRESPArray(br *bufio.Reader) ([]string, error) {
	line, err := br.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(line, "*") {
		return nil, io.EOF
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil || n < 0 {
		return nil, io.EOF
	}
	args := make([]string, 0, n)
	for i := 0; i < n; i++ {
		hdr, err := br.ReadString('\n')
		if err != nil {
			return nil, err
		}
		hdr = strings.TrimRight(hdr, "\r\n")
		if !strings.HasPrefix(hdr, "$") {
			return nil, io.EOF
		}
		sz, err := strconv.Atoi(hdr[1:])
		if err != nil || sz < 0 {
			return nil, io.EOF
		}
		buf := make([]byte, sz+2)
		if _, err = io.ReadFull(br, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:sz]))
	}
	return args, nil
}

func TestCopyAndPurgeRedisAppKV(t *testing.T) {
	ctx := context.Background()
	_, src := startMiniKVRedis(t)
	_, dst := startMiniKVRedis(t)

	const appID int64 = 42
	prefix := appRedisKVPrefix(appID)
	otherKey := appRedisKVPrefix(99) + "untouched"

	k1Val := `{"v":{"score":100},"u":"2026-12-28T00:00:00Z","ver":3}`
	k2Val := `{"v":"session-token","u":"2026-12-28T00:00:00Z","ver":1}`
	k3Val := `{"v":7,"u":"2026-12-28T00:00:00Z","ver":7}`
	k4Val := `{"v":"ephemeral","u":"2026-12-28T00:00:00Z","ver":1}`

	if err := src.Set(ctx, prefix+"profile", k1Val, 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := src.Set(ctx, prefix+"session", k2Val, 2*time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if err := src.Set(ctx, prefix+"counter", k3Val, 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := src.Set(ctx, prefix+"short_ttl", k4Val, 5*time.Second).Err(); err != nil {
		t.Fatal(err)
	}
	if err := src.Set(ctx, otherKey, "other-app", 0).Err(); err != nil {
		t.Fatal(err)
	}

	copied, err := copyRedisAppKV(ctx, src, dst, appID, nil)
	if err != nil {
		t.Fatalf("copyRedisAppKV failed: %v", err)
	}
	if copied != 4 {
		t.Fatalf("expected 4 copied keys, got %d", copied)
	}

	// 验证数据值与版本号原样迁移，且其他应用的键绝不误迁
	gotProfile, err := dst.Get(ctx, prefix+"profile").Result()
	if err != nil || gotProfile != k1Val {
		t.Fatalf("profile mismatch: got=%q err=%v", gotProfile, err)
	}
	if _, err := dst.Get(ctx, otherKey).Result(); err != redis.Nil {
		t.Fatalf("other app key must not be copied, err=%v", err)
	}

	// 验证永久键与 TTL 键的剩余过期时间完整保留（go-redis 对无过期键返回 -1ns）
	if pttl := dst.PTTL(ctx, prefix+"profile").Val(); pttl != -1 {
		t.Fatalf("expected permanent key PTTL=-1, got %v", pttl)
	}
	if pttl := dst.PTTL(ctx, prefix+"session").Val(); pttl <= 30*time.Second || pttl > 2*time.Minute {
		t.Fatalf("expected session PTTL in (30s, 2m], got %v", pttl)
	}

	// 验证同槽位字节容量元键精确同步
	wantBytes := int64(len(k1Val) + len(k2Val) + len(k3Val) + len(k4Val))
	gotBytes, err := dst.Get(ctx, appRedisKVBytesMetaKey(appID)).Int64()
	if err != nil || gotBytes != wantBytes {
		t.Fatalf("bytes meta mismatch: got=%d want=%d err=%v", gotBytes, wantBytes, err)
	}

	// 验证清理源侧时同时移除全部数据键与容量元键，且不影响其他应用
	if err := src.Set(ctx, appRedisKVBytesMetaKey(appID), wantBytes, 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := purgeRedisAppKVOnClient(ctx, src, appID); err != nil {
		t.Fatalf("purgeRedisAppKVOnClient failed: %v", err)
	}
	if _, err := src.Get(ctx, prefix+"profile").Result(); err != redis.Nil {
		t.Fatalf("expected source data key purged, err=%v", err)
	}
	if _, err := src.Get(ctx, appRedisKVBytesMetaKey(appID)).Result(); err != redis.Nil {
		t.Fatalf("expected source bytes meta key purged, err=%v", err)
	}
	if gotOther, err := src.Get(ctx, otherKey).Result(); err != nil || gotOther != "other-app" {
		t.Fatalf("other app key must stay intact after purge: got=%q err=%v", gotOther, err)
	}
}
