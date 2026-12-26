package tunnel

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"
	"github.com/google/uuid"
	"github.com/hashicorp/yamux"
)

const (
	// defaultYamuxKeepAlive 与 defaultYamuxWriteTimeout 统一收口 Hub、边缘网关与 Agent 隧道保活与写超时，
	// 防止不同端参数不一致导致半开连接检测延迟或误断线。
	defaultYamuxKeepAlive    = 15 * time.Second
	defaultYamuxWriteTimeout = 15 * time.Second
)

// NewYamuxConfig 返回全链路统一的多路复用会话配置（Hub / Gateway / Agent 共用）。
func NewYamuxConfig() *yamux.Config {
	cfg := yamux.DefaultConfig()
	cfg.KeepAliveInterval = defaultYamuxKeepAlive
	cfg.ConnectionWriteTimeout = defaultYamuxWriteTimeout
	return cfg
}

// CallControlStream 在已建立的 yamux 会话上打开一条控制流，发送单次 JSON 控制信令并同步等待回执。
// 统一收口 Hub→Agent、Hub→Gateway、Gateway→Hub 三处控制调用，避免重复封装与超时口径漂移。
func CallControlStream(ctx context.Context, session *yamux.Session, defaultTimeout time.Duration, command string, payload any, out any) error {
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

	if _, err = st.Write([]byte{StreamTypeControl}); err != nil {
		return gerror.Wrap(err, "写入控制流类型头失败")
	}
	reqEnv := ControlEnvelope{
		ReqID:   uuid.NewString(),
		Command: command,
		Payload: rawPayload,
	}
	if err = json.NewEncoder(st).Encode(reqEnv); err != nil {
		return gerror.Wrap(err, "发送控制指令失败")
	}

	var respEnv ControlEnvelope
	if err = json.NewDecoder(st).Decode(&respEnv); err != nil {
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

// ReadControlEnvelope 从刚 Accept 的控制流中校验首字节类型并解码 ControlEnvelope。
func ReadControlEnvelope(r io.Reader) (*ControlEnvelope, error) {
	br := bufio.NewReader(r)
	streamType, err := br.ReadByte()
	if err != nil {
		return nil, err
	}
	if streamType != StreamTypeControl {
		return nil, gerror.Newf("非法控制流类型字节：0x%02x", streamType)
	}
	var env ControlEnvelope
	if err = json.NewDecoder(br).Decode(&env); err != nil {
		return nil, err
	}
	return &env, nil
}
