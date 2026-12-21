//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	appfeed "pulsefeed/internal/application/feed"
	domfeed "pulsefeed/internal/domain/feed"
	cache "pulsefeed/internal/infra/cache"
	clip "pulsefeed/internal/infra/persistence/clip"
	feed "pulsefeed/internal/infra/persistence/feed"
	action "pulsefeed/internal/infra/persistence/interaction"
)

func TestLatestSharedAcrossAccounts(t *testing.T) {
	ctx := context.Background()
	id := seedClip(t, 123, "shared-latest", time.Now().Add(365*24*time.Hour), 1)
	defer testDB.Delete(&clip.ClipModel{}, id)
	defer testDB.Delete(&action.ActionModel{}, "clip_id=?", id)
	const n = 64
	for i := 1; i <= n; i += 2 {
		if err := testDB.Create(&action.ActionModel{UserID: int64(i), ClipID: id, ActionType: "LIKE", Status: 1}).Error; err != nil {
			t.Fatal(err)
		}
	}
	client := redis.NewClient(&redis.Options{Addr: envOr("PULSEFEED_IT_REDIS_ADDR", defaultRedis), DB: integrationRedisDB})
	defer client.Close()
	repo := &measuredLatest{Repository: feed.New(testDB)}
	pages := &scopedPages{FeedCache: cache.NewFeedCache(client), scope: testSchema}
	svc := appfeed.New(repo, appfeed.WithFeedCache(pages))
	times := burst(t, n, func(i int) error {
		p, err := svc.GetFeed(ctx, &appfeed.FeedRequest{ViewerID: int64(i + 1), Scene: "latest", Limit: 1})
		if err != nil {
			return err
		}
		if len(p.Items) != 1 || p.Items[0].ClipID != id || p.Items[0].Viewer.Liked != (i%2 == 0) {
			return fmt.Errorf("viewer %d state mismatch", i+1)
		}
		return nil
	})
	if repo.reads.Load() != 1 {
		t.Fatalf("shared reads=%d", repo.reads.Load())
	}
	t.Logf("accounts=%d latest_reads=1 p95=%v p99=%v", n, times[60], times[63])
}

func burst(t *testing.T, n int, run func(int) error) []time.Duration {
	t.Helper()
	elapsed := make([]time.Duration, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			begin := time.Now()
			if err := run(i); err != nil {
				t.Error(err)
			}
			elapsed[i] = time.Since(begin)
		}(i)
	}
	close(start)
	wg.Wait()
	sort.Slice(elapsed, func(i, j int) bool { return elapsed[i] < elapsed[j] })
	return elapsed
}

type pipelineMeter struct{ calls atomic.Int64 }

func (m *pipelineMeter) DialHook(next redis.DialHook) redis.DialHook          { return next }
func (m *pipelineMeter) ProcessHook(next redis.ProcessHook) redis.ProcessHook { return next }
func (m *pipelineMeter) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		if len(cmds) > 0 && (cmds[0].Name() == "zadd" || cmds[0].Name() == "zrange") {
			m.calls.Add(1)
		}
		return next(ctx, cmds)
	}
}

// 仅在专用的空 Redis 14 库运行。使用 TTL 回收，不清理共享键。
func TestFeedScale(t *testing.T) {
	if os.Getenv("PULSEFEED_IT_SCALE") != "1" {
		t.Skip("set PULSEFEED_IT_SCALE=1 on a dedicated Redis instance")
	}
	ctx := context.Background()
	client := redis.NewClient(&redis.Options{Addr: envOr("PULSEFEED_IT_REDIS_ADDR", defaultRedis), DB: 14})
	defer client.Close()
	if n, err := client.DBSize(ctx).Result(); err != nil || n != 0 {
		t.Fatalf("need empty DB 14: size=%d err=%v", n, err)
	}
	m := &pipelineMeter{}
	client.AddHook(m)
	c := cache.NewFeedCache(client)
	const n = 9999
	ids := make([]int64, n)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	for _, size := range []int{1, 500} {
		e := domfeed.InboxEntry{ClipID: 42, CreatorID: 7, PublishedAt: time.Now()}
		m.calls.Store(0)
		begin := time.Now()
		for i := 0; i < n; i += size {
			var err error
			if size == 1 {
				err = c.AddInboxEntries(ctx, ids[i], []domfeed.InboxEntry{e})
			} else {
				err = c.PushInboxes(ctx, ids[i:min(i+size, n)], e)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("fanout n=%d batch=%d pipelines=%d elapsed=%v", n, size, m.calls.Load(), time.Since(begin))
		if m.calls.Load() != int64((n+size-1)/size) {
			t.Fatal("unexpected pipeline count")
		}
		for _, id := range []int64{1, 500, n} {
			items, err := c.ListInbox(ctx, id, nil, 2)
			if err != nil || len(items) != 1 || items[0].ClipID != 42 {
				t.Fatalf("invalid inbox %d %v", id, err)
			}
		}
		for i := range ids {
			ids[i] += n
		}
	}
	for i := 1; i <= 500; i++ {
		if err := c.RecordHotScore(ctx, int64(i), float64(i)); err != nil {
			t.Fatal(err)
		}
	}
	for _, shared := range []bool{false, true} {
		m.calls.Store(0)
		elapsed := burst(t, 64, func(i int) error {
			var items []domfeed.HotItem
			var err error
			if shared {
				items, _, err = c.HotSnapshot(ctx, nil)
			} else {
				items, err = c.ListHotWindow(ctx)
			}
			if err != nil {
				return err
			}
			if len(items) != 500 || items[0].ClipID != 500 {
				return fmt.Errorf("unexpected rank")
			}
			return nil
		})
		if shared && m.calls.Load() > 2 {
			t.Errorf("duplicated rank loads %d", m.calls.Load())
		}
		t.Logf("hot shared=%t reads=%d p95=%v p99=%v", shared, m.calls.Load(), elapsed[60], elapsed[63])
	}
}
