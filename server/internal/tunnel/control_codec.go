package tunnel

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/google/uuid"
	"github.com/hashicorp/yamux"
)

const (
	// defaultYamuxKeepAlive 与 defaultYamuxWriteTimeout 统一收口 Hub、边缘网关与 Agent 隧道保活与写超时：
	// 30s 保活仍在常规 NAT / 反代 60s 空闲断连安全区内，同时将空闲隧道保活包直接减半。
	defaultYamuxKeepAlive    = 30 * time.Second
	defaultYamuxWriteTimeout = 20 * time.Second

	// defaultHeartbeatIntervalSec 控制 Agent 与边缘网关的默认心跳间隔（秒），
	// 既保留分钟级监控趋势 3 点/分钟采样，又较旧版 10s 减少 50% 心跳次数。
	defaultHeartbeatIntervalSec = 20
	minHeartbeatIntervalSec     = 5
	maxHeartbeatIntervalSec     = 60

	// controlGzipThreshold 控制流自动启用 gzip 的载荷字节阈值（超过 1KB 压缩，典型 JSON 可压掉 80%~90%）。
	controlGzipThreshold = 1024
	// maxControlGzipFrameSize 单个压缩控制帧上限（32MB），防止畸形长度前缀触发 OOM。
	maxControlGzipFrameSize = 32 << 20
)

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	},
}

// NewYamuxConfig 返回全链路统一的多路复用会话配置（Hub / Gateway / Agent 共用）。
func NewYamuxConfig() *yamux.Config {
	cfg := yamux.DefaultConfig()
	cfg.KeepAliveInterval = defaultYamuxKeepAlive
	cfg.ConnectionWriteTimeout = defaultYamuxWriteTimeout
	return cfg
}

// ResolveHeartbeatInterval 解析心跳间隔（支持通过 FNDECK_HEARTBEAT_INTERVAL_SEC 在 5~60s 内微调，默认 20s）。
func ResolveHeartbeatInterval() time.Duration {
	raw := strings.TrimSpace(os.Getenv("FNDECK_HEARTBEAT_INTERVAL_SEC"))
	if raw == "" {
		return time.Duration(defaultHeartbeatIntervalSec) * time.Second
	}
	sec, err := strconv.Atoi(raw)
	if err != nil {
		return time.Duration(defaultHeartbeatIntervalSec) * time.Second
	}
	if sec < minHeartbeatIntervalSec {
		sec = minHeartbeatIntervalSec
	}
	if sec > maxHeartbeatIntervalSec {
		sec = maxHeartbeatIntervalSec
	}
	return time.Duration(sec) * time.Second
}

// SupportsGzipCapability 判断握手请求头或响应头是否声明支持控制流 gzip 压缩。
func SupportsGzipCapability(h http.Header) bool {
	if h == nil {
		return false
	}
	for _, v := range h.Values(HeaderTunnelCapabilities) {
		for _, item := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(item), TunnelCapGzip) {
				return true
			}
		}
	}
	return false
}

// ApplyTunnelCapabilityHeader 向握手请求头注入本端支持的控制流能力声明。
func ApplyTunnelCapabilityHeader(h http.Header) {
	if h != nil {
		h.Set(HeaderTunnelCapabilities, TunnelCapGzip)
	}
}

// TunnelCapabilityUpgradeHeader 在服务端 WebSocket Upgrade 时返回给支持能力协商的客户端，完成双向确认。
func TunnelCapabilityUpgradeHeader(reqHeader http.Header) (respHeader http.Header, supportsGzip bool) {
	if !SupportsGzipCapability(reqHeader) {
		return nil, false
	}
	h := http.Header{}
	h.Set(HeaderTunnelCapabilities, TunnelCapGzip)
	return h, true
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func gzipCompressBytes(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	gw := gzipWriterPool.Get().(*gzip.Writer)
	gw.Reset(&buf)
	if _, err := gw.Write(raw); err != nil {
		gw.Reset(io.Discard)
		gzipWriterPool.Put(gw)
		return nil, err
	}
	if err := gw.Close(); err != nil {
		gw.Reset(io.Discard)
		gzipWriterPool.Put(gw)
		return nil, err
	}
	gw.Reset(io.Discard)
	gzipWriterPool.Put(gw)
	return buf.Bytes(), nil
}

// buildGzipControlFrame 构造定长压缩帧：[1B 0x03][4B 大端压缩长度][gzip 字节]。
// 显式定长边界确保双向复用 yamux 流在不半关闭写端的情况下也能零阻塞精确读取。
func buildGzipControlFrame(gz []byte) []byte {
	frame := make([]byte, 1+4+len(gz))
	frame[0] = StreamTypeControlGzip
	binary.BigEndian.PutUint32(frame[1:5], uint32(len(gz)))
	copy(frame[5:], gz)
	return frame
}

func decodeGzipFramedEnvelope(r io.Reader) (*ControlEnvelope, int64, error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return nil, 0, err
	}
	compLen := binary.BigEndian.Uint32(lenBuf[:])
	if compLen == 0 || compLen > maxControlGzipFrameSize {
		return nil, 4, gerror.Newf("非法压缩控制帧长度：%d", compLen)
	}
	payload := make([]byte, compLen)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, int64(4 + len(payload)), err
	}
	gr, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		return nil, int64(4 + compLen), gerror.Wrap(err, "解压控制流失败")
	}
	gr.Multistream(false)
	defer gr.Close()
	var env ControlEnvelope
	if err = json.NewDecoder(gr).Decode(&env); err != nil {
		return nil, int64(4 + compLen), err
	}
	return &env, int64(4 + compLen), nil
}

// WriteControlRequestEnvelope 将控制指令信封写入控制流（大载荷且对端支持时自动走 StreamTypeControlGzip 定长压缩帧）。
func WriteControlRequestEnvelope(w io.Writer, env ControlEnvelope, allowGzip bool) error {
	raw, err := json.Marshal(env)
	if err != nil {
		return gerror.Wrap(err, "序列化控制信封失败")
	}
	raw = append(raw, '\n')
	if allowGzip && len(raw) > controlGzipThreshold {
		if gz, gErr := gzipCompressBytes(raw); gErr == nil && len(gz)+5 < len(raw)+1 {
			frame := buildGzipControlFrame(gz)
			if _, err = w.Write(frame); err != nil {
				return gerror.Wrap(err, "写入压缩控制帧失败")
			}
			recordControlTx(int64(len(frame)), int64(len(raw)+1), true)
			return nil
		}
	}
	frame := make([]byte, 1+len(raw))
	frame[0] = StreamTypeControl
	copy(frame[1:], raw)
	if _, err = w.Write(frame); err != nil {
		return gerror.Wrap(err, "写入控制帧失败")
	}
	recordControlTx(int64(len(frame)), int64(len(frame)), false)
	return nil
}

// WriteControlResponseEnvelope 将控制响应信封写回控制流：
// 当响应超过 1KB 且对端支持 gzip 时，写入定长 0x03 压缩帧（JSON 对象首字节必为 '{'，天然自识别且 100% 兼容旧版）。
func WriteControlResponseEnvelope(w io.Writer, env ControlEnvelope, allowGzip bool) error {
	raw, err := json.Marshal(env)
	if err != nil {
		return gerror.Wrap(err, "序列化控制响应失败")
	}
	raw = append(raw, '\n')
	if allowGzip && len(raw) > controlGzipThreshold {
		if gz, gErr := gzipCompressBytes(raw); gErr == nil && len(gz)+5 < len(raw) {
			frame := buildGzipControlFrame(gz)
			if _, err = w.Write(frame); err != nil {
				return gerror.Wrap(err, "写入压缩控制响应失败")
			}
			recordControlTx(int64(len(frame)), int64(len(raw)), true)
			return nil
		}
	}
	if _, err = w.Write(raw); err != nil {
		return gerror.Wrap(err, "写入控制响应失败")
	}
	recordControlTx(int64(len(raw)), int64(len(raw)), false)
	return nil
}

// DecodeControlEnvelopeAfterType 在已读取首字节 streamType 后解码控制请求信封（兼容明文 0x01 与定长 gzip 0x03）。
func DecodeControlEnvelopeAfterType(streamType byte, r io.Reader) (*ControlEnvelope, error) {
	switch streamType {
	case StreamTypeControl:
		cr := &countingReader{r: r}
		var env ControlEnvelope
		err := json.NewDecoder(cr).Decode(&env)
		recordControlRx(cr.n + 1)
		if err != nil {
			return nil, err
		}
		return &env, nil
	case StreamTypeControlGzip:
		env, n, err := decodeGzipFramedEnvelope(r)
		recordControlRx(n + 1)
		return env, err
	default:
		return nil, gerror.Newf("非法控制流类型字节：0x%02x", streamType)
	}
}

// ReadControlEnvelope 从刚 Accept 的控制流中读取首字节类型并解码 ControlEnvelope（自动兼容明文与 gzip）。
func ReadControlEnvelope(r io.Reader) (*ControlEnvelope, error) {
	br := bufio.NewReader(r)
	streamType, err := br.ReadByte()
	if err != nil {
		return nil, err
	}
	return DecodeControlEnvelopeAfterType(streamType, br)
}

// ReadControlResponseEnvelope 从控制流读取响应信封，自动识别旧版裸 JSON 与新版 0x03 定长 gzip 压缩响应。
func ReadControlResponseEnvelope(r io.Reader) (*ControlEnvelope, error) {
	br := bufio.NewReader(r)
	peek, err := br.Peek(1)
	if err != nil {
		return nil, err
	}
	if peek[0] == StreamTypeControlGzip {
		_, _ = br.ReadByte()
		env, n, decErr := decodeGzipFramedEnvelope(br)
		recordControlRx(n + 1)
		return env, decErr
	}
	cr := &countingReader{r: br}
	var env ControlEnvelope
	err = json.NewDecoder(cr).Decode(&env)
	recordControlRx(cr.n)
	if err != nil {
		return nil, err
	}
	return &env, nil
}

// CallControlStream 在已建立的 yamux 会话上打开一条控制流，发送单次 JSON 控制信令并同步等待回执（兼容旧默认明文调用）。
func CallControlStream(ctx context.Context, session *yamux.Session, defaultTimeout time.Duration, command string, payload any, out any) error {
	return CallControlStreamWithOptions(ctx, session, defaultTimeout, command, payload, out, false)
}

// CallControlStreamWithOptions 在支持双向能力协商的控制隧道上发送控制指令并等待回执，
// 当 allowGzip=true 且序列化后超过 1KB 时自动启用 gzip 压缩，大幅降低大快照与日志批次的跨机流量。
func CallControlStreamWithOptions(ctx context.Context, session *yamux.Session, defaultTimeout time.Duration, command string, payload any, out any, allowGzip bool) error {
	if session == nil || session.IsClosed() {
		return gerror.New("控制隧道会话未就绪或已关闭")
	}
	st, err := session.OpenStream()
	if err != nil {
		return gerror.Wrap(err, "打开控制流失败")
	}
	defer st.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = st.SetDeadline(deadline)
	} else {
		if defaultTimeout <= 0 {
			defaultTimeout = 10 * time.Second
		}
		_ = st.SetDeadline(time.Now().Add(defaultTimeout))
	}

	var rawPayload json.RawMessage
	switch v := payload.(type) {
	case nil:
	case json.RawMessage:
		rawPayload = v
	default:
		rawPayload, err = json.Marshal(v)
		if err != nil {
			return gerror.Wrap(err, "序列化控制指令载荷失败")
		}
	}

	reqEnv := ControlEnvelope{
		ReqID:   uuid.NewString(),
		Command: command,
		Payload: rawPayload,
	}
	if err = WriteControlRequestEnvelope(st, reqEnv, allowGzip); err != nil {
		return err
	}

	respEnv, err := ReadControlResponseEnvelope(st)
	if err != nil {
		return gerror.Wrap(err, "读取控制回执失败")
	}
	if respEnv.Error != "" {
		return gerror.New(respEnv.Error)
	}
	if out != nil && len(respEnv.Payload) > 0 {
		if rawOut, ok := out.(*json.RawMessage); ok {
			*rawOut = respEnv.Payload
		} else if err = json.Unmarshal(respEnv.Payload, out); err != nil {
			return gerror.Wrap(err, "解析控制返回数据失败")
		}
	}
	return nil
}
