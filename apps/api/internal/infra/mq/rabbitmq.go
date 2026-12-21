// rabbitmq.go 封装 RabbitMQ 连接、三组交换机/队列声明、事件发布与手动 ack 的消费循环。
package inframq

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	appclip "pulsefeed/internal/application/clip"
	appimpression "pulsefeed/internal/application/impression"
	appaction "pulsefeed/internal/application/interaction"
	"pulsefeed/internal/domain/messaging"
	"pulsefeed/internal/infra/config"

	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	// dialTimeout 限制建立 AMQP 连接的最长时长，避免服务启动被不可达的 broker 长时间阻塞。
	dialTimeout = 5 * time.Second
	// publishTimeout 限制单次发布的等待时长。
	publishTimeout = 5 * time.Second
	// consumePrefetch 限制单个消费者未确认消息的上限，防止一次性拉取过多消息。
	consumePrefetch = 16
	// EmbeddingRouting 是向量生成队列的路由键；配置项仅给出队列名，路由键按命名形态补全。
	EmbeddingRouting = "clip.embedding"
	// MaxDeliveryAttempts 是单条消息可重试次数上限；达到上限仍失败则转入死信队列。
	MaxDeliveryAttempts = 3
)

// DeadLetterNames 返回死信交换机、死信队列与死信路由键，命名由业务交换机与队列推导。
func DeadLetterNames(exchange, queue, routing string) (dlx, deadQueue, deadRouting string) {
	return exchange + ".dlx", queue + ".dead", "dead." + routing
}

// Client 是 RabbitMQ 客户端，持有连接与一条串行化使用的发布通道。
type Client struct {
	cfg  config.RabbitMQConfig
	conn *amqp.Connection

	// publishMu 保护 publishCh：amqp 通道不是并发安全的，发布必须串行化。
	publishMu sync.Mutex
	publishCh *amqp.Channel
	returns   <-chan amqp.Return

	// deadRoutes 记录业务队列到死信交换机/路由键的映射，供主动转录死信时使用。
	deadRoutes map[string]deadRoute
}

// New 建立连接并声明三组交换机/队列/绑定；url 为空时返回 nil 表示 MQ 链路禁用。
func New(cfg config.RabbitMQConfig) (*Client, error) {
	if cfg.URL == "" {
		return nil, nil
	}

	conn, err := amqp.DialConfig(cfg.URL, amqp.Config{Dial: amqp.DefaultDial(dialTimeout)})
	if err != nil {
		return nil, fmt.Errorf("连接 RabbitMQ 失败: %w", err)
	}

	client := &Client{cfg: cfg, conn: conn, deadRoutes: make(map[string]deadRoute, 4)}
	if err := client.declareTopology(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return client, nil
}

// Close 关闭发布通道与连接；nil 客户端安全返回。
func (c *Client) Close() {
	if c == nil {
		return
	}
	c.publishMu.Lock()
	defer c.publishMu.Unlock()
	if c.publishCh != nil {
		_ = c.publishCh.Close()
	}
	_ = c.conn.Close()
}

// declareTopology 声明三个交换机、各自的队列与绑定关系。
func (c *Client) declareTopology() error {
	ch, err := c.conn.Channel()
	if err != nil {
		return fmt.Errorf("创建 RabbitMQ 声明通道失败: %w", err)
	}
	defer ch.Close()

	exchanges := []string{
		c.cfg.ClipExchange,
		c.cfg.InteractionExchange,
		c.cfg.ImpressionExchange,
	}
	for _, name := range exchanges {
		if err := ch.ExchangeDeclare(name, "topic", true, false, false, false, nil); err != nil {
			return fmt.Errorf("声明交换机 %q 失败: %w", name, err)
		}
	}

	bindings := []struct {
		queue    string
		exchange string
		routing  string
	}{
		{c.cfg.ClipPublishedQueue, c.cfg.ClipExchange, c.cfg.ClipPublishedRouting},
		{c.cfg.ClipEmbeddingQueue, c.cfg.ClipExchange, EmbeddingRouting},
		{c.cfg.ActionChangedQueue, c.cfg.InteractionExchange, c.cfg.ActionChangedRouting},
		{c.cfg.PlayEventRecordedQueue, c.cfg.ImpressionExchange, c.cfg.PlayEventRecordedRouting},
	}

	// 死信交换机需先于队列声明存在，否则队列参数 x-dead-letter-exchange 无法生效。
	declaredDLX := make(map[string]struct{}, len(bindings))
	for _, b := range bindings {
		dlx, _, _ := DeadLetterNames(b.exchange, b.queue, b.routing)
		if _, ok := declaredDLX[dlx]; ok {
			continue
		}
		if err := ch.ExchangeDeclare(dlx, "topic", true, false, false, false, nil); err != nil {
			return fmt.Errorf("声明死信交换机 %q 失败: %w", dlx, err)
		}
		declaredDLX[dlx] = struct{}{}
	}

	for _, b := range bindings {
		dlx, deadQueue, deadRouting := DeadLetterNames(b.exchange, b.queue, b.routing)
		args := amqp.Table{
			"x-dead-letter-exchange":    dlx,
			"x-dead-letter-routing-key": deadRouting,
		}
		if err := declareQueue(ch, b.queue, b.exchange, b.routing, args); err != nil {
			return err
		}
		// 死信队列自身不再配置死信参数，避免循环死信。
		if err := declareQueue(ch, deadQueue, dlx, deadRouting, nil); err != nil {
			return err
		}
		// 主动转录死信时需要交换机与路由键，按队列名建立映射。
		c.deadRoutes[b.queue] = deadRoute{exchange: dlx, routing: deadRouting, sourceRouting: b.routing}
	}

	// 发布通道在拓扑声明完成后保持打开，供后续 Publish* 串行复用。
	return c.openPublisher()
}

// 初始化时或持有 publishMu 时调用。每个发布通道单独接收退回通知。
func (c *Client) openPublisher() error {
	if c.conn == nil || c.conn.IsClosed() {
		return errors.New("RabbitMQ 连接已关闭")
	}
	publishCh, err := c.conn.Channel()
	if err != nil {
		return fmt.Errorf("创建 RabbitMQ 发布通道失败: %w", err)
	}
	// 开启 publisher confirm：broker 返回 ack/nack 后才算投递成功，
	// 避免“写入连接缓冲区即当成功”导致的静默丢消息。
	if err := publishCh.Confirm(false); err != nil {
		_ = publishCh.Close()
		return fmt.Errorf("开启 publisher confirm 失败: %w", err)
	}
	c.returns = publishCh.NotifyReturn(make(chan amqp.Return, 1))
	c.publishCh = publishCh
	return nil
}

// declareQueue 声明持久化队列（可带死信参数）并绑定到指定交换机与路由键。
func declareQueue(ch *amqp.Channel, queue, exchange, routing string, args amqp.Table) error {
	if _, err := ch.QueueDeclare(queue, true, false, false, false, args); err != nil {
		// 同名队列参数不一致时 broker 返回 406；新增死信参数后旧队列需显式删除才能重建。
		var amqpErr *amqp.Error
		if errors.As(err, &amqpErr) && amqpErr.Code == amqp.PreconditionFailed {
			return fmt.Errorf("队列 %q 已存在且参数不一致（新增死信参数），请删除旧队列后重启（rabbitmqctl delete_queue %s）: %w",
				queue, queue, err)
		}
		return fmt.Errorf("声明队列 %q 失败: %w", queue, err)
	}
	if err := ch.QueueBind(queue, routing, exchange, false, nil); err != nil {
		return fmt.Errorf("绑定队列 %q 到 %q(%s) 失败: %w", queue, exchange, routing, err)
	}
	return nil
}

// PublishClipPublished 投递 clip.published 事件，供扇出消费者使用。
func (c *Client) PublishClipPublished(ctx context.Context, event appclip.ClipPublished) error {
	return c.publish(ctx, c.cfg.ClipExchange, c.cfg.ClipPublishedRouting, event)
}

// PublishClipEmbedding 投递 clip.embedding 事件，由 ClipEmbeddingWorker 生成文本向量。
func (c *Client) PublishClipEmbedding(ctx context.Context, event appclip.ClipPublished) error {
	return c.publish(ctx, c.cfg.ClipExchange, EmbeddingRouting, event)
}

// PublishActionChanged 投递 interaction.action_changed 事件，由 ActionWorker 落库。
func (c *Client) PublishActionChanged(ctx context.Context, event appaction.ActionChanged) error {
	return c.publish(ctx, c.cfg.InteractionExchange, c.cfg.ActionChangedRouting, event)
}

// PublishPlayRecorded 投递 impression.play_recorded 事件，由 PlayEventWorker 消费做曝光补偿。
func (c *Client) PublishPlayRecorded(ctx context.Context, event appimpression.PlayRecorded) error {
	return c.publish(ctx, c.cfg.ImpressionExchange, c.cfg.PlayEventRecordedRouting, event)
}

// publish 将载荷序列化为 JSON 并以持久化消息投递；调用方需保证事件已落库或可重放。
func (c *Client) publish(ctx context.Context, exchange, routing string, payload any) error {
	if c == nil {
		return fmt.Errorf("RabbitMQ 未初始化")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("序列化事件失败: %w", err)
	}
	return c.publishBytes(ctx, exchange, routing, "", body)
}

// PublishRaw 投递已序列化的载荷，供 outbox relay 重放持久化事件。
// messageID 写入 AMQP MessageId，重复投递时下游可据此识别同一事件。
func (c *Client) PublishRaw(ctx context.Context, exchange, routing, messageID string, payload []byte) error {
	if c == nil {
		return fmt.Errorf("RabbitMQ 未初始化")
	}
	return c.publishBytes(ctx, exchange, routing, messageID, payload)
}

// publishBytes 在发布通道上投递消息并等待 broker 的 publisher confirm：
// 收到 ack 且未被退回才返回 nil。无法路由、nack、超时或通道异常都由调用方处理。
func (c *Client) publishBytes(ctx context.Context, exchange, routing, messageID string, body []byte) error {
	return c.publishMessage(ctx, exchange, routing, messageID, nil, body)
}

// publishMessage 投递一条持久化消息并等待 broker 确认；headers 为 nil 时不附加头信息。
func (c *Client) publishMessage(ctx context.Context, exchange, routing, messageID string, headers amqp.Table, body []byte) error {
	// 单次发布超时：broker 异常时不无限等待，便于上层回退同步链路或保留 outbox 事件待重试。
	publishCtx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()

	c.publishMu.Lock()
	defer c.publishMu.Unlock()
	if err := publishCtx.Err(); err != nil {
		return err
	}
	if c.publishCh == nil || c.publishCh.IsClosed() {
		if err := c.openPublisher(); err != nil {
			return err
		}
	}
	// 同一时刻只有一条未决发布。结果不明时弃用该通道，迟到的退回不能影响下一条。
	confirmed := false
	defer func() {
		if !confirmed {
			ch := c.publishCh
			c.publishCh = nil
			c.returns = nil
			// Close 要等待 broker，应避免阻塞已超时的调用者。
			go ch.Close()
		}
	}()

	confirmation, err := c.publishCh.PublishWithDeferredConfirmWithContext(publishCtx, exchange, routing, true, false, amqp.Publishing{
		ContentType:  "application/json",
		DeliveryMode: amqp.Persistent,
		MessageId:    messageID,
		Timestamp:    time.Now(),
		Headers:      headers,
		Body:         body,
	})
	if err != nil {
		return fmt.Errorf("投递事件到 %s(%s) 失败: %w", exchange, routing, err)
	}
	if confirmation == nil {
		// 发布通道已开启 confirm，返回 nil 说明通道状态异常，不能当作投递成功。
		return fmt.Errorf("发布通道未返回确认句柄，无法确认 %s(%s) 的投递结果", exchange, routing)
	}

	acked, err := confirmation.WaitContext(publishCtx)
	if err != nil {
		return fmt.Errorf("等待 %s(%s) 发布确认超时: %w", exchange, routing, err)
	}
	confirmed = true
	// RabbitMQ 对无法路由的 mandatory 消息先退回再确认。
	// 同一通道按顺序分发，等待 confirm 完成后即可非阻塞地检查退回。
	select {
	case ret, open := <-c.returns:
		if !open {
			return errors.New("RabbitMQ 发布通道已关闭")
		}
		return fmt.Errorf("消息被退回 %s(%s): %d %s", exchange, routing, ret.ReplyCode, ret.ReplyText)
	default:
	}
	if !acked {
		return fmt.Errorf("broker 拒绝接收 %s(%s) 的消息（nack）", exchange, routing)
	}
	return nil
}

// Consume 阻塞消费指定队列，逐条回调 handler 并手动 ack/nack；
// ctx 取消后关闭消费通道并返回，实现优雅退出。
func (c *Client) Consume(ctx context.Context, queue string, handler func(context.Context, []byte) error) error {
	if c == nil {
		return fmt.Errorf("RabbitMQ 未初始化")
	}

	deliveries, closeConsumer, err := c.openConsumer(ctx, queue, consumePrefetch)
	if err != nil {
		return err
	}
	defer closeConsumer()

	for {
		select {
		case <-ctx.Done():
			return nil
		case delivery, ok := <-deliveries:
			if !ok {
				// ctx 未取消却读不到投递：连接被 broker 或网络中断，交给主入口记录并退出。
				if ctx.Err() != nil {
					return nil
				}
				return fmt.Errorf("队列 %q 消费通道意外关闭", queue)
			}
			c.settle(ctx, queue, delivery, handler(ctx, delivery.Body))
		}
	}
}

// ConsumeBatch 阻塞消费指定队列，收满 maxBatch 条或等待 maxWait 后整批回调 handler，
// 处理完成后按每条结果单独 ack/nack；handler 必须返回与入参等长的错误切片。
// 同一条消息的重试次数与死信判定与逐条消费保持一致。
func (c *Client) ConsumeBatch(ctx context.Context, queue string, maxBatch int, maxWait time.Duration, handler func(context.Context, [][]byte) []error) error {
	if c == nil {
		return fmt.Errorf("RabbitMQ 未初始化")
	}
	if maxBatch <= 0 {
		return fmt.Errorf("批量消费大小必须为正数: %d", maxBatch)
	}

	deliveries, closeConsumer, err := c.openConsumer(ctx, queue, maxBatch)
	if err != nil {
		return err
	}
	defer closeConsumer()

	batch := make([]amqp.Delivery, 0, maxBatch)

	for {
		// 阻塞等待批次的第一条消息，避免空转。
		select {
		case <-ctx.Done():
			return nil
		case delivery, ok := <-deliveries:
			if !ok {
				if ctx.Err() != nil {
					return nil
				}
				return fmt.Errorf("队列 %q 消费通道意外关闭", queue)
			}
			batch = append(batch, delivery)
		}

		// 收满 maxBatch 或超过 maxWait 即处理，二者取先到者。
		timer := time.NewTimer(maxWait)
	collect:
		for len(batch) < maxBatch {
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
				break collect
			case delivery, ok := <-deliveries:
				if !ok {
					timer.Stop()
					if ctx.Err() != nil {
						return nil
					}
					return fmt.Errorf("队列 %q 消费通道意外关闭", queue)
				}
				batch = append(batch, delivery)
			}
		}
		timer.Stop()

		bodies := make([][]byte, len(batch))
		for i := range batch {
			bodies[i] = batch[i].Body
		}
		errs := handler(ctx, bodies)
		for i := range batch {
			c.settle(ctx, queue, batch[i], errs[i])
		}
		batch = batch[:0]
	}
}

// openConsumer 打开独立消费通道、设置预取上限并启动 ctx 取消时关闭通道的协程。
func (c *Client) openConsumer(ctx context.Context, queue string, prefetch int) (<-chan amqp.Delivery, func(), error) {
	ch, err := c.conn.Channel()
	if err != nil {
		return nil, nil, fmt.Errorf("创建消费通道失败: %w", err)
	}
	if err := ch.Qos(prefetch, 0, false); err != nil {
		_ = ch.Close()
		return nil, nil, fmt.Errorf("设置消费预取上限失败: %w", err)
	}
	deliveries, err := ch.Consume(queue, "", false, false, false, false, nil)
	if err != nil {
		_ = ch.Close()
		return nil, nil, fmt.Errorf("开始消费队列 %q 失败: %w", queue, err)
	}

	// ctx 取消时关闭通道，让 deliveries 通道关闭从而退出阻塞循环。
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = ch.Close()
		case <-done:
		}
	}()
	return deliveries, func() {
		close(done)
		_ = ch.Close()
	}, nil
}

// settle 按单条消息的处理结果执行 ack、重新入队或转入死信；
// 死信转录失败时先重新入队再退避重试，避免“先 ack 后投递”造成消息丢失。
func (c *Client) settle(ctx context.Context, queue string, delivery amqp.Delivery, handleErr error) {
	if handleErr == nil {
		if ackErr := delivery.Ack(false); ackErr != nil {
			log.Printf("warning: 消息确认失败 (delivery_tag=%d): %v", delivery.DeliveryTag, ackErr)
		}
		return
	}

	attempt := nextAttempt(delivery.Headers)
	permanent := messaging.IsPermanent(handleErr)
	exhausted := attempt >= MaxDeliveryAttempts
	if permanent || exhausted {
		reasonText := "不可重试"
		deadReason := DeadReasonPermanent
		if !permanent {
			reasonText = fmt.Sprintf("超过重试上限 %d 次", MaxDeliveryAttempts)
			deadReason = DeadReasonExhausted
		}
		// 主动转录到死信队列并补齐诊断头（原队列/原因/重试次数/错误），
		// 只有 broker 确认接收才 ack 原消息，避免“先 ack 后投递”造成丢失。
		if deadErr := c.forwardDeadLetter(ctx, queue, delivery, deadReason, attempt, handleErr); deadErr != nil {
			log.Printf("error: 消费队列 %q 消息转入死信失败，重新入队避免丢失（%s, delivery_tag=%d）: %v",
				queue, reasonText, delivery.DeliveryTag, deadErr)
			if nackErr := delivery.Nack(false, true); nackErr != nil {
				log.Printf("warning: 消息重新入队失败 (delivery_tag=%d): %v", delivery.DeliveryTag, nackErr)
			}
			select {
			case <-ctx.Done():
			case <-time.After(deadLetterRetryDelay):
			}
			return
		}
		log.Printf("warning: 消费队列 %q 消息已转入死信队列（%s, 处理 %d 次, delivery_tag=%d）: %v",
			queue, reasonText, attempt, delivery.DeliveryTag, handleErr)
		if ackErr := delivery.Ack(false); ackErr != nil {
			log.Printf("warning: 消息确认失败 (delivery_tag=%d): %v", delivery.DeliveryTag, ackErr)
		}
		return
	}

	// Nack alone cannot modify the retry header. Only acknowledge after the
	// replacement has been confirmed AND routed to the original queue.
	headers := amqp.Table{}
	for k, v := range delivery.Headers {
		headers[k] = v
	}
	headers[headerAttempts] = int32(attempt)
	select {
	case <-ctx.Done():
		_ = delivery.Nack(false, true)
		return
	case <-time.After(time.Duration(attempt) * 200 * time.Millisecond):
	}
	err := c.forwardConfirmed(ctx, "", queue, delivery, headers)
	if err != nil {
		log.Printf("retry publish failed queue=%q attempt=%d: %v", queue, attempt, err)
		if e := delivery.Nack(false, true); e != nil {
			log.Printf("retry nack: %v", e)
		}
		select {
		case <-ctx.Done():
		case <-time.After(deadLetterRetryDelay):
		}
		return
	}
	if err := delivery.Ack(false); err != nil {
		log.Printf("retry source ack: %v", err)
	}
}

func nextAttempt(headers amqp.Table) int {
	return min(max(0, headerInt(headers, headerAttempts)), MaxDeliveryAttempts-1) + 1
}

// A private channel isolates mandatory returns from concurrent publishers.
// RabbitMQ sends basic.return before basic.ack for unroutable messages.
func (c *Client) forwardConfirmed(ctx context.Context, exchange, routing string, d amqp.Delivery, headers amqp.Table) error {
	if c.conn == nil || c.conn.IsClosed() {
		return errors.New("RabbitMQ disconnected")
	}
	ctx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()
	ch, err := c.conn.Channel()
	if err != nil {
		return err
	}
	defer ch.Close()
	returned := ch.NotifyReturn(make(chan amqp.Return, 1))
	if err = ch.Confirm(false); err != nil {
		return err
	}
	confirm, err := ch.PublishWithDeferredConfirmWithContext(ctx, exchange, routing, true, false, amqp.Publishing{
		DeliveryMode: amqp.Persistent, ContentType: d.ContentType, MessageId: d.MessageId, Timestamp: d.Timestamp,
		Headers: headers, Body: d.Body, CorrelationId: d.CorrelationId, Type: d.Type,
	})
	if err != nil {
		return err
	}
	if confirm == nil {
		return errors.New("missing publish confirmation")
	}
	ok, err := confirm.WaitContext(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("broker rejected forwarded message")
	}
	select {
	case ret, open := <-returned:
		if !open {
			return errors.New("forwarding channel closed")
		}
		return fmt.Errorf("forwarding returned: %d %s", ret.ReplyCode, ret.ReplyText)
	default:
		return nil
	}
}
