package inframq

import (
	"context"
	"errors"
	amqp "github.com/rabbitmq/amqp091-go"
	"testing"
)

type receipt struct{ acked, requeued bool }

func (r *receipt) Ack(uint64, bool) error                    { r.acked = true; return nil }
func (r *receipt) Nack(_ uint64, _ bool, requeue bool) error { r.requeued = requeue; return nil }
func (r *receipt) Reject(uint64, bool) error                 { panic("unexpected reject") }
func TestRetrySurvivesConsumerChange(t *testing.T) {
	for i := 0; i < MaxDeliveryAttempts; i++ {
		d := amqp.Delivery{Headers: amqp.Table{headerAttempts: int32(i)}}
		if got := nextAttempt(d.Headers); got != i+1 {
			t.Fatalf("attempt %d", got)
		}
		r := &receipt{}
		d.Acknowledger = r
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		(&Client{}).settle(ctx, "test", d, errors.New("temporary DB error"))
		if r.acked || !r.requeued {
			t.Fatalf("lost original at attempt %d", i+1)
		}
	}
}
