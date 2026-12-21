//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	appembedding "pulsefeed/internal/application/embedding"
	appaction "pulsefeed/internal/application/interaction"
	appoutbox "pulsefeed/internal/application/outbox"
	inframq "pulsefeed/internal/infra/mq"
	infraclip "pulsefeed/internal/infra/persistence/clip"
	infraembedding "pulsefeed/internal/infra/persistence/embedding"
	infraoutbox "pulsefeed/internal/infra/persistence/outbox"
)

func TestPublisherRecoversAfterFailedStartup(t *testing.T) {
	cfg, bindings := newDLQTestConfig(fmt.Sprintf("startup%x", time.Now().UnixNano()))
	t.Cleanup(func() { cleanupDLQTopology(t, cfg, bindings) })
	conn := dialAMQP(t, cfg.URL)
	defer conn.close()
	// 在本用例独占的交换机上制造类型冲突，模拟 API 启动时拓扑声明失败。
	if err := conn.ch.ExchangeDeclare(cfg.ClipExchange, "direct", true, false, false, false, nil); err != nil {
		t.Fatal(err)
	}
	pub := inframq.NewActionPublisher(cfg)
	defer pub.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	event := appaction.ActionChanged{UserID: 7, ClipID: 11, ActionType: "LIKE", Active: true, Version: 3}
	if err := pub.PublishActionChanged(ctx, event); err == nil {
		t.Fatal("unexpected success during topology conflict")
	}
	if err := conn.ch.ExchangeDelete(cfg.ClipExchange, true, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	if err := pub.PublishActionChanged(ctx, event); err != nil {
		t.Fatal(err)
	}
	var got appaction.ActionChanged
	if err := json.Unmarshal(consumeOne(t, conn, cfg.ActionChangedQueue).Body, &got); err != nil || got != event {
		t.Fatalf("received %+v, err=%v", got, err)
	}
}

// 已存在的交换机也可能没有匹配的队列。仅等 confirm 会误判为已发送。
func TestRelayUnroutableRecovery(t *testing.T) {
	cfg, bindings := newDLQTestConfig(fmt.Sprintf("route%x", time.Now().UnixNano()))
	client, err := inframq.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	t.Cleanup(func() { cleanupDLQTopology(t, cfg, bindings) })
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn := dialAMQP(t, cfg.URL)
	defer conn.close()
	const topic = "it.route"
	event := infraoutbox.EventModel{EventID: uniqueKey("missing-route"), Topic: topic, Payload: []byte(`{"clip_id":1}`), NextAttemptAt: time.Now().Add(-time.Second)}
	if err := testDB.Create(&event).Error; err != nil {
		t.Fatal(err)
	}
	defer testDB.Delete(&event)
	relay := appoutbox.NewRelay(infraoutbox.New(testDB.Where("id = ?", event.ID)), client, map[string]appoutbox.Route{topic: {Exchange: cfg.ClipExchange, RoutingKey: "it.unbound"}})
	read := func() infraoutbox.EventModel {
		var row infraoutbox.EventModel
		if err := testDB.First(&row, event.ID).Error; err != nil {
			t.Fatal(err)
		}
		return row
	}
	if err := relay.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	row := read()
	if row.Status != infraoutbox.StatusPending || row.Attempts != 1 || row.PublishedAt != nil || !strings.Contains(row.LastError, "312") {
		t.Fatalf("无匹配路由时 status=%s attempts=%d lastError=%q", row.Status, row.Attempts, row.LastError)
	}
	if err := conn.ch.QueueBind(cfg.ClipEmbeddingQueue, "it.unbound", cfg.ClipExchange, false, nil); err != nil {
		t.Fatal(err)
	}
	// 只推进这条测试事件的重试时间。
	if err := testDB.Model(&event).Update("next_attempt_at", time.Now().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	if err := relay.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if read().Status != infraoutbox.StatusPublished {
		t.Fatal("恢复绑定后没有确认投递")
	}
	if got := consumeOne(t, conn, cfg.ClipEmbeddingQueue); got.MessageId != event.EventID {
		t.Fatalf("重试时事件 ID 变更: %s", got.MessageId)
	}
}

// 验证同一连接上的发布通道被 broker 关闭后，下一次正常投递能恢复。
func TestPublishChannelRecovery(t *testing.T) {
	cfg, bindings := newDLQTestConfig(fmt.Sprintf("reopen%x", time.Now().UnixNano()))
	client, err := inframq.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	t.Cleanup(func() { cleanupDLQTopology(t, cfg, bindings) })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.PublishRaw(ctx, cfg.ClipExchange+".missing", "none", "bad", []byte("{}")); err == nil {
		t.Fatal("不存在的交换机没有返回错误")
	}
	if err := client.PublishRaw(ctx, cfg.ClipExchange, cfg.ClipPublishedRouting, "ok", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	conn := dialAMQP(t, cfg.URL)
	defer conn.close()
	if got := consumeOne(t, conn, cfg.ClipPublishedQueue); got.MessageId != "ok" {
		t.Fatal("恢复后收到错误的事件")
	}
}

func TestEmbeddingBacklogRecovery(t *testing.T) {
	cfg, bindings := newDLQTestConfig(fmt.Sprintf("backlog%x", time.Now().UnixNano()))
	client, err := inframq.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	t.Cleanup(func() { cleanupDLQTopology(t, cfg, bindings) })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn := dialAMQP(t, cfg.URL)
	defer conn.close()
	const count = 32
	ids := make([]int64, 0, count)
	defer func() {
		if len(ids) > 0 {
			testDB.Where("clip_id IN ?", ids).Delete(&infraembedding.ClipEmbeddingModel{})
			testDB.Delete(&infraclip.ClipModel{}, ids)
		}
	}()
	for i := 0; i < count; i++ {
		id := seedClip(t, 8139, fmt.Sprintf("recovery-%d", i), time.Now(), 1)
		ids = append(ids, id)
		body := []byte(fmt.Sprintf(`{"clip_id":%d}`, id))
		if err := client.PublishRaw(ctx, cfg.ClipExchange, inframq.EmbeddingRouting, uniqueKey(fmt.Sprint(i)), body); err != nil {
			t.Fatal(err)
		}
	}
	assertDepth := func(want int) {
		q, err := conn.ch.QueueInspect(cfg.ClipEmbeddingQueue)
		if err != nil || q.Messages != want {
			t.Fatalf("ready=%d want=%d err=%v", q.Messages, want, err)
		}
	}
	assertDepth(count)
	// 模拟消费者在收到消息、尚未 ACK 时退出，仅关闭本测试的消费通道。
	ch, err := conn.conn.Channel()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := ch.Get(cfg.ClipEmbeddingQueue, false); err != nil || !ok {
		t.Fatalf("Get: %v %v", ok, err)
	}
	if err := ch.Close(); err != nil {
		t.Fatal(err)
	}
	worker := appembedding.NewWorker(appembedding.New(infraembedding.New(testDB)))
	start := time.Now()
	handled := 0
	err = client.Consume(ctx, cfg.ClipEmbeddingQueue, func(ctx context.Context, body []byte) error {
		if err := worker.Handle(ctx, body); err != nil {
			cancel()
			return err
		}
		handled++
		if handled == count {
			cancel()
		}
		return nil
	})
	if err != nil || handled != count {
		t.Fatalf("handled=%d err=%v", handled, err)
	}
	assertDepth(0)
	var rows int64
	if err := testDB.Model(&infraembedding.ClipEmbeddingModel{}).Where("clip_id IN ? AND dim = 256", ids).Count(&rows).Error; err != nil || rows != count {
		t.Fatalf("rows=%d err=%v", rows, err)
	}
	t.Logf("backlog=%d rows=%d elapsed=%v", count, rows, time.Since(start))
}
