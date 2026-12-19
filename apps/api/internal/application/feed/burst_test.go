package appfeed

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	domfeed "pulsefeed/internal/domain/feed"
)

// Each simulated storage read costs 5 ms. No database or Redis is contacted.
type burstStrategy struct {
	*sfStrategy
	calls atomic.Int64
}

func (s *burstStrategy) Load(ctx context.Context, _ *FeedRequest, _ *domfeed.Cursor, _ int) (*Page, error) {
	s.calls.Add(1)
	select {
	case <-time.After(5 * time.Millisecond):
		return s.page, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func BenchmarkLatestBurst(b *testing.B) {
	for _, n := range []int{1, 16, 64} {
		for _, mode := range []string{"disabled", "cold", "warm"} {
			b.Run(fmt.Sprintf("%s/%d", mode, n), func(b *testing.B) {
				strategy := &burstStrategy{sfStrategy: newSFStrategy(&Page{Entries: []*domfeed.FeedEntry{{ClipID: 1}}})}
				req := &FeedRequest{Scene: string(domfeed.SceneLatest), Limit: 1}
				svc := newSFService(newSFCache(), strategy.sfStrategy, 2*time.Second)
				if mode == "disabled" {
					svc.cache = nil
				}
				read := func() {
					page, err := svc.loadFeedPage(context.Background(), strategy, req, nil, 2)
					if err != nil || page == nil || len(page.Entries) != 1 || page.Entries[0].ClipID != 1 {
						b.Errorf("unexpected page %v, err %v", page, err)
					}
				}
				if mode == "warm" {
					read()
					strategy.calls.Store(0)
				}
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if mode == "cold" {
						svc.cache = newSFCache()
					}
					var wg sync.WaitGroup
					start := make(chan struct{})
					wg.Add(n)
					for j := 0; j < n; j++ {
						go func() { defer wg.Done(); <-start; read() }()
					}
					close(start)
					wg.Wait()
				}
				b.ReportMetric(float64(strategy.calls.Load())/float64(b.N), "loads/burst")
			})
		}
	}
}
