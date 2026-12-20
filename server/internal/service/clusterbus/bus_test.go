package clusterbus

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/ayflying/fndeck/server/internal/service/redisclient"
)

func TestDispatchRawMessageIgnoresSelfAndInvokesRemote(t *testing.T) {
	called := ""
	RegisterHandler("test.topic", func(_ context.Context, payload string) {
		called = payload
	})

	// 本实例自身消息应被忽略
	selfMsg, _ := json.Marshal(eventEnvelope{
		Sender:  instanceID,
		Topic:   "test.topic",
		Payload: "self-payload",
	})
	dispatchRawMessage(context.Background(), string(selfMsg))
	if called != "" {
		t.Fatalf("自身发出的广播不应重复触发本地回调，got=%q", called)
	}

	// 其他副本发出的消息应正常分发
	remoteMsg, _ := json.Marshal(eventEnvelope{
		Sender:  "remote-peer-01",
		Topic:   "test.topic",
		Payload: "remote-payload",
	})
	dispatchRawMessage(context.Background(), string(remoteMsg))
	if called != "remote-payload" {
		t.Fatalf("远端广播应触发回调，got=%q want=remote-payload", called)
	}
}

func TestRedisPubSubBroadcastIntegration(t *testing.T) {
	redisclient.Reset()
	t.Cleanup(redisclient.Reset)

	rdb := redisclient.Default()
	if rdb == nil {
		t.Skip("未配置 FNDECK_REDIS_URL，跳过 Redis Pub/Sub 集群事件集成测试")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	gotCh := make(chan string, 1)
	RegisterHandler("test.redis.topic", func(_ context.Context, payload string) {
		select {
		case gotCh <- payload:
		default:
		}
	})

	sub := rdb.Subscribe(ctx, ChannelName)
	defer sub.Close()
	if _, err := sub.Receive(ctx); err != nil {
		t.Fatalf("订阅 Redis 集群事件频道失败: %v", err)
	}

	// 模拟另一个 Hub 副本往共享频道发布事件
	raw, _ := json.Marshal(eventEnvelope{
		Sender:  "remote-hub-replica-2",
		Topic:   "test.redis.topic",
		Payload: "reload-ok",
	})
	if err := rdb.Publish(ctx, ChannelName, raw).Err(); err != nil {
		t.Fatalf("发布 Redis 集群事件失败: %v", err)
	}

	select {
	case msg := <-sub.Channel():
		dispatchRawMessage(ctx, msg.Payload)
	case <-ctx.Done():
		t.Fatalf("等待 Redis Pub/Sub 消息超时")
	}

	select {
	case payload := <-gotCh:
		if payload != "reload-ok" {
			t.Fatalf("回调收到 payload 不匹配: got=%q want=reload-ok", payload)
		}
	default:
		t.Fatalf("远端 Redis Pub/Sub 广播未触发本地订阅回调")
	}
}
