package cache

import (
	"context"
	"github.com/redis/go-redis/v9"
	"os"
	dom "pulsefeed/internal/domain/interaction"
	"sort"
	"sync/atomic"
	"testing"
	"time"
)

// Opt in only with an isolated Redis: this measures the cache stage, not HTTP or MQ.
func BenchmarkActionHotClip(b *testing.B) {
	addr := os.Getenv("PF_BENCH_REDIS")
	if addr == "" {
		b.Skip("set PF_BENCH_REDIS to a disposable Redis address")
	}
	client := redis.NewClient(&redis.Options{Addr: addr, Password: os.Getenv("PF_BENCH_PASSWORD")})
	defer client.Close()
	c := NewFeedCache(client)
	ctx := context.Background()
	id := time.Now().UnixNano()
	var seq atomic.Int64
	samples := make([]time.Duration, b.N)
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			i := seq.Add(1)
			start := time.Now()
			r, err := c.SetActionState(ctx, i, id, dom.ActionLike, true)
			samples[i-1] = time.Since(start)
			if err != nil || !r.Changed {
				b.Errorf("write %d: %v", i, err)
				return
			}
		}
	})
	b.StopTimer()
	if b.Failed() {
		return
	}
	if n, _, err := c.sumActionCounts(ctx, id); err != nil || n != int64(b.N) {
		b.Fatalf("count %d want %d: %v", n, b.N, err)
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	b.ReportMetric(float64(samples[(b.N-1)*99/100].Microseconds())/1000, "ms/p99")
	b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "writes/s")
}
