package inframq

import (
	"context"
	"errors"
	"log"
	"sync"
	"sync/atomic"
	"time"

	appaction "pulsefeed/internal/application/interaction"
	"pulsefeed/internal/infra/config"
)

// ActionPublisher 仅供 API 使用。连接断开时由一个请求恢复拓扑，其余请求同步落库。
type ActionPublisher struct {
	mu      sync.Mutex
	cfg     config.RabbitMQConfig
	client  atomic.Pointer[Client]
	retryAt time.Time
	delay   time.Duration
}

func NewActionPublisher(cfg config.RabbitMQConfig) *ActionPublisher {
	if cfg.URL == "" {
		return nil
	}
	p := &ActionPublisher{cfg: cfg}
	_, _ = p.connection()
	return p
}

// Close releases the current connection when the API shuts down.
func (p *ActionPublisher) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.client.Swap(nil).Close()
}

func (p *ActionPublisher) connection() (*Client, error) {
	if c := p.client.Load(); c != nil && !c.conn.IsClosed() {
		return c, nil
	}
	if !p.mu.TryLock() {
		return nil, errors.New("MQ reconnecting")
	}
	defer p.mu.Unlock()
	if c := p.client.Load(); c != nil && !c.conn.IsClosed() {
		return c, nil
	}
	if time.Now().Before(p.retryAt) {
		return nil, errors.New("MQ backoff")
	}
	c, err := New(p.cfg)
	if err != nil {
		p.delay = min(30*time.Second, max(time.Second, 2*p.delay))
		p.retryAt = time.Now().Add(p.delay)
		log.Printf("MQ 暂不可用，%s 后重试: %v", p.delay, err)
		return nil, err
	}
	p.client.Store(c)
	p.delay = 0
	return c, nil
}

func (p *ActionPublisher) PublishActionChanged(ctx context.Context, event appaction.ActionChanged) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c, err := p.connection()
	if err != nil {
		return err
	}
	return c.PublishActionChanged(ctx, event)
}
