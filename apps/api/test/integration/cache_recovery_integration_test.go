//go:build integration

package integration

import (
	"context"
	"fmt"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	obs "pulsefeed/internal/application/observability"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	appfeed "pulsefeed/internal/application/feed"
	domfeed "pulsefeed/internal/domain/feed"
	infracache "pulsefeed/internal/infra/cache"
	infraaccount "pulsefeed/internal/infra/persistence/account"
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

type latestMetrics struct {
	obs.Metrics
	hits, misses atomic.Int64
}

func (*latestMetrics) ObserveFeed(string, string, time.Duration) {}
func (m *latestMetrics) ObserveCache(result string) {
	switch result {
	case "hit":
		m.hits.Add(1)
	case "miss":
		m.misses.Add(1)
	}
}

type latestTrace struct {
	logger.Interface
	query string
}

func (l *latestTrace) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sql, _ := fc()
	if strings.Contains(sql, "pf_clips AS c") {
		l.query = sql
	}
}

// Capture the actual GORM statement outside the timed portion.
func explainLatest(t *testing.T, ctx context.Context, cursor *domfeed.Cursor, db *gorm.DB) string {
	t.Helper()
	trace := &latestTrace{Interface: logger.Discard}
	repo := infrafeed.New(db.Session(&gorm.Session{Logger: trace}))
	if _, err := repo.ListLatestPage(ctx, cursor, 11); err != nil || trace.query == "" {
		t.Fatalf("capture latest: %v", err)
	}
	var rows []struct {
		Table, Type, Key, Extra string
		Rows                    int64
	}
	if err := db.Raw("EXPLAIN " + trace.query).Scan(&rows).Error; err != nil || len(rows) == 0 {
		t.Fatalf("EXPLAIN: %v", err)
	}
	for _, r := range rows {
		t.Logf("cursor=%t table=%s access=%s key=%s estimated=%d extra=%s", cursor != nil, r.Table, r.Type, r.Key, r.Rows, r.Extra)
	}
	return trace.query
}

func TestLatestJoinedPlan(t *testing.T) {
	if err := infrafeed.EnsureTimelineIndex(testDB); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct{ rows, every int }{{2000, 1}, {20000, 1}, {20000, 10}} {
		t.Run(fmt.Sprintf("rows%d_public%d", scenario.rows, 100/scenario.every), func(t *testing.T) {
			measureLatestPlan(t, scenario.rows, scenario.every)
		})
	}
}

func measureLatestPlan(t *testing.T, size, every int) {
	t.Helper()
	tx := testDB.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	now := time.Now().Truncate(time.Second)
	var profiles []infraaccount.UserProfileModel
	var clips []infraclip.ClipModel
	for i := 0; i < 100; i++ {
		profiles = append(profiles, infraaccount.UserProfileModel{UserID: int64(880000 + i), Nickname: fmt.Sprintf("author%d", i)})
	}
	for i := 0; i < size; i++ {
		status := 1
		if i%every != 0 {
			status = 2
		}
		clips = append(clips, infraclip.ClipModel{CreatorID: profiles[i%100].UserID, Title: "timeline", VideoURL: "/test.mp4", Status: status, IdempotencyKey: fmt.Sprintf("plan-%d", i), PublishedAt: now.Add(time.Duration(i) * time.Second)})
	}
	for _, v := range []any{&profiles, &clips} {
		if err := tx.CreateInBatches(v, 200).Error; err != nil {
			t.Fatal(err)
		}
	}
	var stats []infraclip.ClipStatsModel
	for _, c := range clips {
		stats = append(stats, infraclip.ClipStatsModel{ClipID: c.ID})
	}
	if err := tx.CreateInBatches(&stats, 200).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	middle := clips[size/2]
	for _, cursor := range []*domfeed.Cursor{nil, {PublishedAt: middle.PublishedAt, ClipID: middle.ID}} {
		query := explainLatest(t, ctx, cursor, tx)
		var plan string
		if err := tx.Raw("EXPLAIN ANALYZE " + query).Row().Scan(&plan); err != nil {
			t.Fatal(err)
		}
		t.Logf("actual plan, cursor=%t:\n%s", cursor != nil, plan)
		// Diagnostic only. The optimizer and host load vary across runners.
		reader := infrafeed.New(tx)
		var elapsed []time.Duration
		for i := 0; i < 30; i++ {
			start := time.Now()
			rows, err := reader.ListLatestPage(ctx, cursor, 11)
			elapsed = append(elapsed, time.Since(start))
			if err != nil || len(rows) != 11 {
				t.Fatalf("read: rows=%d err=%v", len(rows), err)
			}
		}
		sort.Slice(elapsed, func(i, j int) bool { return elapsed[i] < elapsed[j] })
		t.Logf("rows=%d public=%d%% cursor=%t reads=30 p95=%v", size, 100/every, cursor != nil, elapsed[28])
	}
}

func TestLatestCacheRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := infrafeed.EnsureTimelineIndex(testDB); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	ids := make([]int64, 0, 30)
	defer func() {
		if len(ids) > 0 {
			testDB.Delete(&infraclip.ClipModel{}, ids)
		}
	}()
	for i := 0; i < 30; i++ {
		ids = append(ids, seedClip(t, 7301, fmt.Sprintf("cache-%d-%d", now.UnixNano(), i), now.Add(time.Duration(i)*time.Second), 1))
	}
	explainLatest(t, ctx, nil, testDB)
	explainLatest(t, ctx, &domfeed.Cursor{PublishedAt: now.Add(20 * time.Second), ClipID: ids[20]}, testDB)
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
		client := redis.NewClient(&redis.Options{Addr: envOr("PULSEFEED_IT_REDIS_ADDR", defaultRedis), DB: integrationRedisDB})
		if err := client.Ping(ctx).Err(); err != nil {
			t.Fatal(err)
		}
		return client
	}
	client := open()
	defer client.Close()
	pages := &scopedPages{FeedCache: infracache.NewFeedCache(client)}
	metrics := new(latestMetrics)
	cached := appfeed.New(repo, appfeed.WithFeedCache(pages), appfeed.WithMetrics(metrics))
	direct := appfeed.New(repo)
	const batches = 10
	for _, n := range []int{1, 16, 64} {
		for _, mode := range []string{"direct", "cold", "warm"} {
			svc := cached
			if mode == "direct" {
				svc = direct
			}
			var reads, hits, misses int64
			var elapsed time.Duration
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
				metrics.hits.Store(0)
				metrics.misses.Store(0)
				begin := time.Now()
				close(start)
				wg.Wait()
				elapsed += time.Since(begin)
				hits += metrics.hits.Load()
				misses += metrics.misses.Load()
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
			if mode != "direct" && hits+misses != int64(len(latencies)) {
				t.Fatal("missing page observations")
			}
			t.Logf("mode=%s concurrency=%d requests=%d mysql_reads=%d p95=%v p99=%v req_per_s=%.1f hits=%d misses=%d", mode, n, len(latencies), reads, latencies[(95*len(latencies)+99)/100-1], latencies[(99*len(latencies)+99)/100-1], float64(len(latencies))/elapsed.Seconds(), hits, misses)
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
