//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	appfeed "pulsefeed/internal/application/feed"
	apprec "pulsefeed/internal/application/recommendation"
	dom "pulsefeed/internal/domain/interaction"
	cache "pulsefeed/internal/infra/cache"
	clip "pulsefeed/internal/infra/persistence/clip"
	embedding "pulsefeed/internal/infra/persistence/embedding"
	feed "pulsefeed/internal/infra/persistence/feed"
	interaction "pulsefeed/internal/infra/persistence/interaction"
	rec "pulsefeed/internal/infra/persistence/recommendation"
)

func TestRankingDuringWrites(t *testing.T) {
	ctx := context.Background()
	r := rec.New(testDB)
	client := redis.NewClient(&redis.Options{Addr: envOr("PULSEFEED_IT_REDIS_ADDR", defaultRedis), DB: integrationRedisDB})
	defer client.Close()
	c := cache.NewFeedCache(client)
	engine := apprec.NewWithRankStore(r, embedding.New(testDB), c)
	svc := appfeed.New(feed.New(testDB), appfeed.WithFeedCache(c), appfeed.WithForYouStrategy(engine))
	const n = 80
	ids := make([]int64, 0, n)
	defer func() {
		if len(ids) > 0 {
			testDB.Delete(&clip.ClipStatsModel{}, "clip_id IN ?", ids)
			testDB.Delete(&clip.ClipModel{}, ids)
		}
	}()
	published := time.Now().Add(-time.Minute)
	for i := 0; i < n; i++ {
		id := seedClip(t, 71001+int64(i%8), fmt.Sprintf("rank-%d", i), published, 1)
		ids = append(ids, id)
		if err := testDB.Create(&clip.ClipStatsModel{ClipID: id, LikeCount: int64(1000000 - i*10000)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	req := appfeed.FeedRequest{ViewerID: 74353, Scene: "for-you", Limit: 10}
	seen := map[int64]bool{}
	start := time.Now()
	for i := 0; i < 8; i++ {
		p, err := svc.GetFeed(ctx, &req)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range p.Items {
			if seen[row.ClipID] {
				t.Fatalf("duplicate clip %d on page %d", row.ClipID, i+1)
			}
			seen[row.ClipID] = true
			if row.ClipID == ids[n-1] && row.Stats.LikeCount != 5000000 {
				t.Fatal("stale counts")
			}
		}
		if i == 0 {
			if err := testDB.Model(&clip.ClipStatsModel{}).Where("clip_id=?", ids[n-1]).UpdateColumn("like_count", 5000000).Error; err != nil {
				t.Fatal(err)
			}
		}
		if !p.HasMore {
			break
		}
		req.Cursor = p.NextCursor
	}
	for _, id := range ids {
		if !seen[id] {
			t.Fatalf("lost clip %d, got %d distinct", id, len(seen))
		}
	}
	t.Logf("8 pages, %d unique, elapsed=%v", len(seen), time.Since(start))
}

func TestHotClipWriteBurst(t *testing.T) {
	runHotWrites(t, 1, false)
}

func TestHotClipBatchContention(t *testing.T) {
	t.Run("missing", func(t *testing.T) { runHotWrites(t, 8, false) })
	t.Run("existing", func(t *testing.T) { runHotWrites(t, 8, true) })
}

// 全局 InnoDB 计数只能在独占实例上做差。
func lockTotals(t *testing.T) (int64, int64) {
	t.Helper()
	if os.Getenv("PULSEFEED_IT_SCALE") != "1" {
		return 0, 0
	}
	var waits, ms int64
	err := testDB.Raw(`SELECT MAX(IF(VARIABLE_NAME='Innodb_row_lock_waits',VARIABLE_VALUE,NULL)),
 MAX(IF(VARIABLE_NAME='Innodb_row_lock_time',VARIABLE_VALUE,NULL))
 FROM performance_schema.global_status WHERE VARIABLE_NAME IN ('Innodb_row_lock_waits','Innodb_row_lock_time')`).Row().Scan(&waits, &ms)
	if err != nil {
		t.Fatal(err)
	}
	return waits, ms
}

func runHotWrites(t *testing.T, batch int, existing bool) {
	ctx := context.Background()
	id := seedActionClip(t, 73537, "write-burst")
	repo := interaction.New(testDB)
	if existing {
		if err := testDB.Create(&clip.ClipStatsModel{ClipID: id}).Error; err != nil {
			t.Fatal(err)
		}
	}
	const users, rounds = 32, 10
	w0, m0 := lockTotals(t)
	start := time.Now()
	for round := 1; round <= rounds; round++ {
		burst(t, users/batch, func(i int) error {
			changes := make([]dom.ActionChange, batch)
			for j := range changes {
				changes[j] = dom.ActionChange{UserID: int64(81000 + i*batch + j), ActionType: dom.ActionLike, Active: round%2 == 1, Version: int64(round)}
			}
			if batch == 1 {
				_, err := repo.SetAction(ctx, id, changes[0])
				return err
			}
			results, err := repo.ApplyBatch(ctx, id, changes)
			if err != nil {
				return err
			}
			for _, r := range results {
				if !r.Changed {
					return fmt.Errorf("round %d: expected status change", round)
				}
			}
			return nil
		})
		want := int64(users * (round % 2))
		if n, _ := readClipStats(t, id); n != want {
			t.Fatalf("round %d like_count=%d want %d", round, n, want)
		}
	}
	elapsed := time.Since(start)
	t.Logf("writes=%d batch=%d concurrency=%d throughput=%.1f/s", users*rounds, batch, users/batch, users*rounds/elapsed.Seconds())
	if os.Getenv("PULSEFEED_IT_SCALE") == "1" {
		w, m := lockTotals(t)
		t.Logf("InnoDB waits=%d cumulative_ms=%d", w-w0, m-m0)
	}
}

func TestBatchCountersRespectEventOrder(t *testing.T) {
	ctx := context.Background()
	id := seedActionClip(t, 73538, "counter-order")
	repo := interaction.New(testDB)
	like := dom.ActionChange{UserID: 1, ActionType: dom.ActionLike, Active: true, Version: 1}
	if _, err := repo.SetAction(ctx, id, like); err != nil {
		t.Fatal(err)
	}
	// 模拟统计行丢失。先取消再点赞应为 1，先收藏再取消应为 0。
	if err := testDB.Delete(&clip.ClipStatsModel{}, "clip_id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	changes := []dom.ActionChange{
		{UserID: 1, ActionType: dom.ActionLike, Version: 2},
		{UserID: 2, ActionType: dom.ActionSave, Version: 1, Active: true},
		{UserID: 1, ActionType: dom.ActionLike, Version: 3, Active: true},
		{UserID: 2, ActionType: dom.ActionSave, Version: 2},
	}
	for pass := 0; pass < 2; pass++ {
		results, err := repo.ApplyBatch(ctx, id, changes)
		if err != nil {
			t.Fatal(err)
		}
		for i, r := range results {
			if r.Changed != (pass == 0) {
				t.Fatalf("pass=%d event=%d changed=%v", pass, i, r.Changed)
			}
		}
		if likes, saves := readClipStats(t, id); likes != 1 || saves != 0 {
			t.Fatalf("likes=%d saves=%d", likes, saves)
		}
	}
}
