//go:build integration

package integration

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	appfeed "pulsefeed/internal/application/feed"
	domfeed "pulsefeed/internal/domain/feed"
	infracache "pulsefeed/internal/infra/cache"
	infraclip "pulsefeed/internal/infra/persistence/clip"
	infrafeed "pulsefeed/internal/infra/persistence/feed"
)

// 只统计实际进入 MySQL 仓储的最新页读取，保留原始 SQL 和缓存实现。
type measuredLatest struct {
	*infrafeed.Repository
	reads atomic.Int64
}

func (r *measuredLatest) ListLatestPage(ctx context.Context, cursor *domfeed.Cursor, limit int) ([]*domfeed.FeedEntry, error) {
	r.reads.Add(1)
	return r.Repository.ListLatestPage(ctx, cursor, limit)
}

// 保留真实版本读取，为每批附加独立命名空间。首页键由原 TTL 到期，不清库。
type scopedPages struct {
	*infracache.FeedCache
	scope string
}

func (c *scopedPages) FeedVersion(ctx context.Context) (string, error) {
	v, err := c.FeedCache.FeedVersion(ctx)
	return c.scope + ":" + v, err
}

func TestLatestCacheRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := infrafeed.EnsureTimelineIndex(testDB); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ids := make([]int64, 0, 30)
	defer func() {
		if len(ids) > 0 {
			testDB.Delete(&infraclip.ClipModel{}, ids)
		}
	}()
	for i := 0; i < 30; i++ {
		ids = append(ids, seedClip(t, 7301, fmt.Sprintf("cache-%d-%d", now.UnixNano(), i), now.Add(time.Duration(i)*time.Second), 1))
	}
	repo := &measuredLatest{Repository: infrafeed.New(testDB)}
	req := appfeed.FeedRequest{Scene: "latest", Limit: 10}
	baseline, err := appfeed.New(repo).GetFeed(ctx, &req)
	if err != nil || len(baseline.Items) != req.Limit || !baseline.HasMore {
		t.Fatalf("baseline: %v", err)
	}
	check := func(svc *appfeed.Service) error {
		request := req
		got, err := svc.GetFeed(ctx, &request)
		if err != nil {
			return err
		}
		if len(got.Items) != req.Limit || !got.HasMore {
			return fmt.Errorf("page size or has_more changed")
		}
		for i, item := range got.Items {
			if item.ClipID != baseline.Items[i].ClipID || item.Title != baseline.Items[i].Title {
				return fmt.Errorf("item %d changed", i)
			}
		}
		return nil
	}
	open := func() *redis.Client {
		client := redis.NewClient(&redis.Options{Addr: envOr("PULSEFEED_IT_REDIS_ADDR", defaultRedis), DB: 15})
		if err := client.Ping(ctx).Err(); err != nil {
			t.Fatal(err)
		}
		return client
	}
	client := open()
	defer client.Close()
	pages := &scopedPages{FeedCache: infracache.NewFeedCache(client)}
	cached := appfeed.New(repo, appfeed.WithFeedCache(pages))
	direct := appfeed.New(repo)
	const batches = 10
	for _, n := range []int{1, 16, 64} {
		for _, mode := range []string{"direct", "cold", "warm"} {
			svc := cached
			if mode == "direct" {
				svc = direct
			}
			var reads int64
			var latencies []time.Duration
			for batch := 0; batch < batches; batch++ {
				pages.scope = fmt.Sprintf("%s:%d:%d:%s:%d", testSchema, now.UnixNano(), n, mode, batch)
				if mode == "warm" {
					if err := check(svc); err != nil {
						t.Fatal(err)
					}
				}
				repo.reads.Store(0)
				var wg sync.WaitGroup
				start := make(chan struct{})
				samples := make([]time.Duration, n)
				errs := make([]error, n)
				for i := 0; i < n; i++ {
					wg.Add(1)
					go func(i int) {
						defer wg.Done()
						<-start
						begin := time.Now()
						errs[i] = check(svc)
						samples[i] = time.Since(begin)
					}(i)
				}
				close(start)
				wg.Wait()
				for _, err := range errs {
					if err != nil {
						t.Fatal(err)
					}
				}
				calls := repo.reads.Load()
				want := map[string]int64{"direct": int64(n), "cold": 1, "warm": 0}[mode]
				if calls != want {
					t.Fatalf("%s concurrency=%d batch=%d reads=%d", mode, n, batch, calls)
				}
				reads += calls
				latencies = append(latencies, samples...)
			}
			sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
			t.Logf("mode=%s concurrency=%d requests=%d mysql_reads=%d p95=%v", mode, n, len(latencies), reads, latencies[(95*len(latencies)+99)/100-1])
		}
	}
	// 仅断开测试客户端，已有 Redis 容器和其他客户端不受影响。
	faulty := open()
	faultCache := &scopedPages{FeedCache: infracache.NewFeedCache(faulty), scope: fmt.Sprintf("%s:fault:%d", testSchema, now.UnixNano())}
	service := appfeed.New(repo, appfeed.WithFeedCache(faultCache))
	if err := faulty.Close(); err != nil {
		t.Fatal(err)
	}
	repo.reads.Store(0)
	if err := check(service); err != nil || repo.reads.Load() != 1 {
		t.Fatalf("cache failure fallback: %v", err)
	}
	faultCache.FeedCache = infracache.NewFeedCache(client)
	for i := 0; i < 2; i++ {
		if err := check(service); err != nil {
			t.Fatal(err)
		}
	}
	if repo.reads.Load() != 2 {
		t.Fatalf("expected fallback, refill, hit; reads=%d", repo.reads.Load())
	}
}
