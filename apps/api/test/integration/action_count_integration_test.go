//go:build integration

// action_count_integration_test.go 用真实 MySQL + Redis 复现「分片计数永远从 0 累加」的原始缺陷：
// DB 里 like_count=100、Redis 为空时点赞，接口返回值与 DB 都必须是 101；
// 再次清空本用例缓存（模拟重启/缓存丢失）后继续点赞，计数仍从 DB 基线出发保持对齐。
// 依赖 setup_integration_test.go 的独立 schema 与 Redis DB 15。
package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	dom "pulsefeed/internal/domain/interaction"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	appaction "pulsefeed/internal/application/interaction"
	infracache "pulsefeed/internal/infra/cache"
	infraclip "pulsefeed/internal/infra/persistence/clip"
	infrafeed "pulsefeed/internal/infra/persistence/feed"
	infraaction "pulsefeed/internal/infra/persistence/interaction"
)

// syncActionPublisher 把 action_changed 事件同步交给 Worker 处理，
// 在进程内等价复现「Redis 先写 → MQ → Worker 落库」的异步链路，无需等待真实 MQ。
type syncActionPublisher struct {
	worker *appaction.ActionWorker
}

// PublishActionChanged 实现事件投递端口。
func (p syncActionPublisher) PublishActionChanged(ctx context.Context, event appaction.ActionChanged) error {
	body, err := json.Marshal(event)
	if err != nil {
		return err
	}
	return p.worker.Handle(ctx, body)
}

// TestActionCountSeedsFromDBStats 验证计数缓存以 pf_clip_stats 为基线，Redis 为空时不再从 0 起算。
func TestActionCountSeedsFromDBStats(t *testing.T) {
	ctx := context.Background()
	client, clearCache := scopedRedis(t)
	const creatorID int64 = 9201
	clipID := seedClip(t, creatorID, "it-action-count", time.Now(), 1)
	if err := testDB.Create(&infraclip.ClipStatsModel{ClipID: clipID, LikeCount: 100}).Error; err != nil {
		t.Fatalf("写入计数基线失败: %v", err)
	}
	// 本用例的 clip 发布在当前时刻，会出现在 latest 首页；跑完即删，避免污染分页等共享 schema 的用例。
	t.Cleanup(func() {
		testDB.Delete(&infraclip.ClipStatsModel{}, "clip_id = ?", clipID)
		testDB.Delete(&infraclip.ClipModel{}, "id = ?", clipID)
	})

	repo := infraaction.New(testDB)
	cache := infracache.NewFeedCache(client, infracache.WithActionStatsReader(infrafeed.New(testDB)), infracache.WithActionReader(repo))
	publisher := syncActionPublisher{worker: appaction.NewActionWorker(repo)}
	service := appaction.New(repo, appaction.WithAsyncActionPipeline(cache, publisher))

	readDBLikeCount := func() int64 {
		t.Helper()
		var stats infraclip.ClipStatsModel
		if err := testDB.Take(&stats, "clip_id = ?", clipID).Error; err != nil {
			t.Fatalf("读取 pf_clip_stats 失败: %v", err)
		}
		return stats.LikeCount
	}

	// 第一次点赞：接口返回基线 100 + 增量 1 = 101，Worker 落库后 DB 也是 101。
	result, err := service.Like(ctx, 9211, clipID, uniqueKey("it-action-like-1"))
	if err != nil {
		t.Fatalf("第一次点赞失败: %v", err)
	}
	if result.LikeCount != 101 {
		t.Fatalf("第一次点赞返回 LikeCount=%d，期望 101（Redis 为空时未按 DB 基线种子化）", result.LikeCount)
	}
	if dbLike := readDBLikeCount(); dbLike != 101 {
		t.Fatalf("第一次点赞后 DB like_count=%d，期望 101", dbLike)
	}

	// 再次清空本用例缓存，模拟重启/缓存丢失：下一次点赞仍应得到 102，而不是从 0 重新开始。
	clearCache()
	result, err = service.Like(ctx, 9212, clipID, uniqueKey("it-action-like-2"))
	if err != nil {
		t.Fatalf("清空本用例缓存 后点赞失败: %v", err)
	}
	if result.LikeCount != 102 {
		t.Fatalf("清空本用例缓存 后 LikeCount=%d，期望 102（应重新以 DB 基线种子化）", result.LikeCount)
	}
	if dbLike := readDBLikeCount(); dbLike != 102 {
		t.Fatalf("清空本用例缓存 后 DB like_count=%d，期望 102", dbLike)
	}

	// Expire only this user's keys, keeping the count baseline and shards intact.
	key := fmt.Sprintf("pf:v1:action:state:%d:9211:LIKE", clipID)
	expire := func() {
		t.Helper()
		for _, k := range []string{key, key + ":version"} {
			if ttl, err := client.TTL(ctx, k).Result(); err != nil || ttl <= 0 || ttl > 7*24*time.Hour {
				t.Fatalf("ttl %s %v %v", k, ttl, err)
			}
			if !client.Expire(ctx, k, 0).Val() {
				t.Fatal("missing key", k)
			}
		}
	}
	// 9211 was cleared with the test namespace. Its prior like must not increment again.
	for round := 0; round < 5; round++ {
		ch := make(chan error, 16)
		for i := 0; i < 16; i++ {
			go func() {
				r, e := service.Like(ctx, 9211, clipID, uniqueKey(fmt.Sprintf("restore-%d-%d", round, i)))
				if e == nil && r.LikeCount != 102 {
					e = fmt.Errorf("count=%d", r.LikeCount)
				}
				ch <- e
			}()
		}
		for i := 0; i < 16; i++ {
			if e := <-ch; e != nil {
				t.Error(e)
			}
		}
		if readDBLikeCount() != 102 {
			t.Fatal("duplicate like persisted")
		}
		expire()
	}
	result, err = service.Unlike(ctx, 9211, clipID, uniqueKey("restore-unlike"))
	if err != nil || result.LikeCount != 101 || readDBLikeCount() != 101 {
		t.Fatalf("restored unlike: %+v %v", result, err)
	}
	// Repeat with an independent SAVE watermark and a cold state cache.
	key = fmt.Sprintf("pf:v1:action:state:%d:9211:SAVE", clipID)
	for step, active := range []bool{true, true, false, false, true} {
		op := service.Save
		want := int64(1)
		if !active {
			op = service.Unsave
			want = 0
		}
		out, e := op(ctx, 9211, clipID, uniqueKey(fmt.Sprintf("save-restore-%d", step)))
		if e != nil || out.SaveCount != want {
			t.Fatalf("save active=%v: %+v %v", active, out, e)
		}
		likes, saves := readClipStats(t, clipID)
		if likes != 101 || saves != want {
			t.Fatalf("unexpected counters: %d %d", likes, saves)
		}
		var row infraaction.ActionModel
		if e := testDB.Where("clip_id=? AND user_id=? AND action_type=?", clipID, 9211, "SAVE").Take(&row).Error; e != nil {
			t.Fatal(e)
		}
		v, e := client.Get(ctx, key+":version").Int64()
		if e != nil || v <= 0 || row.Version != v {
			t.Fatalf("version cache=%d db=%d err=%v", v, row.Version, e)
		}
		expire()
	}
	t.Logf("计数单一真相验收通过：DB 基线 100 → 点赞 101 → 清空本用例缓存 → 点赞 102，接口与 DB 始终一致")
}

func TestFallbackRepairAfterRedisClientFailure(t *testing.T) {
	ctx := context.Background()
	up, _ := scopedRedis(t)
	down := redis.NewClient(up.Options())
	_ = down.Close()
	id := seedClip(t, 9271, "fallback-repair", time.Now(), 1)
	t.Cleanup(func() {
		testDB.Delete(&infraaction.ActionModel{}, "clip_id=?", id)
		testDB.Delete(&infraclip.ClipStatsModel{}, "clip_id=?", id)
		testDB.Delete(&infraclip.ClipModel{}, "id=?", id)
	})
	repo := infraaction.New(testDB)
	makeCache := func(client *redis.Client) *infracache.FeedCache {
		return infracache.NewFeedCache(client, infracache.WithActionStatsReader(infrafeed.New(testDB)), infracache.WithActionReader(repo))
	}
	cache := makeCache(up)
	pub := syncActionPublisher{worker: appaction.NewActionWorker(repo, appaction.WithActionCommitTracker(cache))}
	normal := appaction.New(repo, appaction.WithAsyncActionPipeline(cache, pub))
	outage := appaction.New(repo, appaction.WithAsyncActionPipeline(makeCache(down), pub))
	if _, err := normal.Like(ctx, 1, id, "first"); err != nil {
		t.Fatal(err)
	}
	if _, err := outage.Unlike(ctx, 1, id, "second"); err != nil {
		t.Fatal(err)
	}
	if err := repo.DrainRepairs(ctx, cache.RepairFallback); err != nil {
		t.Fatal(err)
	}
	result, err := normal.Like(ctx, 2, id, "third")
	if err != nil || result.LikeCount != 1 {
		t.Fatalf("after recovery %+v err=%v", result, err)
	}
}

func TestDelayedActionReplay(t *testing.T) {
	ctx := context.Background()
	client, _ := scopedRedis(t)
	repo := infraaction.New(testDB)
	cache := infracache.NewFeedCache(client, infracache.WithActionStatsReader(infrafeed.New(testDB)), infracache.WithActionReader(repo))
	for i, svc := range []*appaction.Service{appaction.New(repo), appaction.New(repo, appaction.WithAsyncActionPipeline(cache, syncActionPublisher{worker: appaction.NewActionWorker(repo)}))} {
		prefix := fmt.Sprintf("delayed-%d", i)
		id := seedClip(t, 9221, prefix, time.Now(), 1)
		defer testDB.Delete(&infraclip.ClipModel{}, "id=?", id)
		defer testDB.Delete(&infraclip.ClipStatsModel{}, "clip_id=?", id)
		defer testDB.Delete(&infraaction.ActionModel{}, "clip_id=?", id)
		if err := testDB.Create(&infraclip.ClipStatsModel{ClipID: id}).Error; err != nil {
			t.Fatal(err)
		}
		for _, kind := range []dom.ActionType{dom.ActionLike, dom.ActionSave} {
			on, off := svc.Like, svc.Unlike
			if kind == dom.ActionSave {
				on, off = svc.Save, svc.Unsave
			}
			key := uniqueKey(prefix + string(kind))
			if _, err := on(ctx, 9222, id, key); err != nil {
				t.Fatal(err)
			}
			if _, err := off(ctx, 9222, id, key+"-off"); err != nil {
				t.Fatal(err)
			}
			_, version, err := repo.LoadAction(ctx, 9222, id, kind)
			if err != nil || version == 0 {
				t.Fatal(version, err)
			}
			replay, err := on(ctx, 9222, id, key)
			if err != nil || replay.Changed || !replay.Active {
				t.Fatal(replay, err)
			}
			if _, err := off(ctx, 9222, id, key); !errors.Is(err, dom.ErrActionConflict) {
				t.Fatal(err)
			}
			active, after, err := repo.LoadAction(ctx, 9222, id, kind)
			likes, saves := readClipStats(t, id)
			if err != nil || active || after != version || likes != 0 || saves != 0 {
				t.Fatal(kind, active, after, version, likes, saves, err)
			}
		}
	}
}

// Simulate a lost API completion before and after a worker commit.
func TestActionReceiptRecovery(t *testing.T) {
	ctx := context.Background()
	repo := infraaction.New(testDB)
	id := seedClip(t, 9223, "receipt", time.Now(), 1)
	defer testDB.Delete(&infraclip.ClipModel{}, "id=?", id)
	defer testDB.Delete(&infraclip.ClipStatsModel{}, "clip_id=?", id)
	defer testDB.Delete(&infraaction.ActionModel{}, "clip_id=?", id)
	defer testDB.Delete(&infraaction.ActionReceipt{}, "clip_id=?", id)
	if err := testDB.Create(&infraclip.ClipStatsModel{ClipID: id}).Error; err != nil {
		t.Fatal(err)
	}
	svc := appaction.New(repo)
	for i := 0; i < 2; i++ {
		user := int64(9400 + i)
		key := uniqueKey(fmt.Sprintf("recover-%d", i))
		c := dom.ActionChange{UserID: user, ActionType: dom.ActionLike, Active: true, IdempotencyKey: key, Version: 1}
		if _, err := repo.BeginAction(ctx, id, &c); err != nil || c.ReceiptID == 0 {
			t.Fatal(c, err)
		}
		if _, err := svc.Like(ctx, user, id, key); !errors.Is(err, dom.ErrActionConflict) {
			t.Fatal(err)
		}
		if i == 0 {
			if _, err := repo.SetAction(ctx, id, c); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := repo.ApplyBatch(ctx, id, []dom.ActionChange{c}); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.Unlike(ctx, user, id, key+"-off"); err != nil {
				t.Fatal(err)
			}
		}
		for n := 0; n < 2; n++ {
			got, err := svc.Like(ctx, user, id, key)
			if err != nil || got.Changed || got.Active != (i == 0) || got.LikeCount != 1 {
				t.Fatal(got, err)
			}
		}
	}
}

// Pause only the first publish so another replica can retry before FinishAction.
type receiptGate struct {
	worker  syncActionPublisher
	entered chan struct{}
	release chan struct{}
}

func (p receiptGate) PublishActionChanged(ctx context.Context, event appaction.ActionChanged) error {
	select {
	case p.entered <- struct{}{}:
		select {
		case <-p.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	default:
	}
	return p.worker.PublishActionChanged(ctx, event)
}

func TestActionReceiptAcrossReplicas(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	const viewer int64 = 9227
	id := seedActionClip(t, 9226, "receipt")
	if err := testDB.Create(&infraclip.ClipStatsModel{ClipID: id}).Error; err != nil {
		t.Fatal(err)
	}
	defer testDB.Delete(&infraaction.ActionReceipt{}, "clip_id=?", id)
	client, clear := scopedRedis(t)
	repo := infraaction.New(testDB)
	cache := infracache.NewFeedCache(client, infracache.WithActionStatsReader(infrafeed.New(testDB)), infracache.WithActionReader(repo))
	gate := receiptGate{syncActionPublisher{worker: appaction.NewActionWorker(repo)}, make(chan struct{}, 1), make(chan struct{})}
	first := appaction.New(repo, appaction.WithAsyncActionPipeline(cache, gate))
	second := appaction.New(infraaction.New(testDB))
	key := uniqueKey("replica")
	done := make(chan error, 1)
	go func() {
		_, err := first.Like(ctx, viewer, id, key)
		done <- err
	}()
	select {
	case <-gate.entered:
	case err := <-done:
		t.Fatalf("did not reach async publisher: %v", err)
	case <-ctx.Done():
		close(gate.release)
		<-done
		t.Fatal(ctx.Err())
	}
	_, pending := second.Like(ctx, viewer, id, key)
	close(gate.release)
	if err := <-done; err != nil || !errors.Is(pending, dom.ErrActionConflict) {
		t.Fatalf("first=%v pending retry=%v", err, pending)
	}
	if _, err := second.Unlike(ctx, viewer, id, key+"-off"); err != nil {
		t.Fatal(err)
	}
	_, before, err := repo.LoadAction(ctx, viewer, id, dom.ActionLike)
	if err != nil || before == 0 {
		t.Fatal(before, err)
	}
	clear()
	replay, err := first.Like(ctx, viewer, id, key)
	if err != nil || replay == nil || replay.Changed || !replay.Active || replay.LikeCount != 1 {
		t.Fatalf("expected original response without mutation: %+v err=%v", replay, err)
	}
	active, after, err := repo.LoadAction(ctx, viewer, id, dom.ActionLike)
	likes, _ := readClipStats(t, id)
	if err != nil || active || before != after || likes != 0 || len(gate.entered) != 0 {
		t.Fatalf("active=%v versions=%d/%d likes=%d republished=%d err=%v", active, before, after, likes, len(gate.entered), err)
	}
}
