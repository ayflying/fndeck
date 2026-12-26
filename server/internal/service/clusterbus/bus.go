// Package clusterbus 提供基于 Redis Pub/Sub 的多副本 Hub 集群轻量事件总线。
// 用于热配置变更（OTLP/S3/计费单价/平台策略）及短期内存缓存失效（计费账户、静态站点、自定义域名）的秒级跨副本同步。
// 未配置 Redis 时自动降级为单机空操作，不阻断主流程。
package clusterbus

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/gogf/gf/v2/frame/g"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

const (
	// ChannelName 所有多副本 Hub 共享的集群事件 Pub/Sub 频道名。
	ChannelName = "fnd:cluster:events"

	// 标准跨副本同步事件主题
	TopicSysConfigReload       = "sysconfig.reload"
	TopicBillingInvalidateUser = "billing.invalidate_user"
	TopicStaticInvalidateApp   = "static.invalidate_app"
	TopicDomainInvalidate      = "domain.invalidate"
	TopicDataPoolInvalidate    = "datapool.invalidate"
	TopicMigrationInvalidate   = "migration.invalidate"
	TopicDataTokenInvalidate   = "datatoken.invalidate"
)

// HandlerFunc 定义收到远端副本事件广播后的回调函数。
type HandlerFunc func(ctx context.Context, payload string)

type eventEnvelope struct {
	Sender  string `json:"sender"`
	Topic   string `json:"topic"`
	Payload string `json:"payload"`
}

var (
	instanceID = genInstanceID()
	startOnce  sync.Once

	handlerMu sync.RWMutex
	handlers  = make(map[string][]HandlerFunc)
)

func genInstanceID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// RegisterHandler 为指定主题注册集群事件回调（可在启动时按模块注册，避免包间循环依赖）。
func RegisterHandler(topic string, fn HandlerFunc) {
	if strings.TrimSpace(topic) == "" || fn == nil {
		return
	}
	handlerMu.Lock()
	handlers[topic] = append(handlers[topic], fn)
	handlerMu.Unlock()
}

// Publish 向集群内其他 Hub 副本广播一条同步事件（非阻塞、短超时，Redis 未启用时静默忽略）。
func Publish(ctx context.Context, topic, payload string) {
	rdb := redisclient.Default()
	if rdb == nil || strings.TrimSpace(topic) == "" {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	raw, err := json.Marshal(eventEnvelope{
		Sender:  instanceID,
		Topic:   topic,
		Payload: payload,
	})
	if err != nil {
		return
	}
	pubCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	if err = rdb.Publish(pubCtx, ChannelName, raw).Err(); err != nil {
		g.Log().Warningf(ctx, "集群广播事件发布失败 topic=%s err=%v", topic, err)
	}
}

// Start 启动后台 Redis Pub/Sub 订阅循环（幂等，断线自动退避重连；无 Redis 时不启动）。
func Start(ctx context.Context) {
	startOnce.Do(func() {
		if redisclient.Default() == nil {
			return
		}
		go subscribeLoop(ctx)
	})
}

func subscribeLoop(ctx context.Context) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		rdb := redisclient.Default()
		if rdb == nil {
			return
		}
		sub := rdb.Subscribe(ctx, ChannelName)
		if _, err := sub.Receive(ctx); err != nil {
			_ = sub.Close()
			g.Log().Warningf(ctx, "集群事件总线订阅失败，%s 后重试: %v", backoff, err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 15*time.Second {
				backoff *= 2
			}
			continue
		}

		backoff = time.Second
		g.Log().Infof(ctx, "fndeck 多副本集群事件总线已连接（channel=%s, instance=%s）", ChannelName, instanceID)
		ch := sub.Channel()
	readLoop:
		for {
			select {
			case <-ctx.Done():
				_ = sub.Close()
				return
			case msg, ok := <-ch:
				if !ok {
					_ = sub.Close()
					break readLoop
				}
				dispatchRawMessage(ctx, msg.Payload)
			}
		}
	}
}

func dispatchRawMessage(ctx context.Context, raw string) {
	var env eventEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return
	}
	// 忽略本实例自己发出的广播，避免重复执行
	if env.Sender == instanceID || env.Topic == "" {
		return
	}
	handlerMu.RLock()
	list := append([]HandlerFunc(nil), handlers[env.Topic]...)
	handlerMu.RUnlock()

	for _, fn := range list {
		fn(ctx, env.Payload)
	}
}
