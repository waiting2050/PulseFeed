package cache

import (
	"context"
	"errors"
	"testing"
	"time"

	feed "pulsefeed/internal/domain/feed"
	dom "pulsefeed/internal/domain/interaction"
)

// Execute an action after taking the MySQL snapshot but before EXEC, without sleeps.
type interleavedStats struct {
	*fakeActionStats
	afterRead func()
	fail      bool
}

func (s *interleavedStats) BatchGetStats(ctx context.Context, ids []int64) (map[int64]*feed.EntryStats, error) {
	if s.fail {
		return nil, errors.New("stats unavailable")
	}
	rows, err := s.fakeActionStats.BatchGetStats(ctx, ids)
	if run := s.afterRead; run != nil {
		s.afterRead = nil
		run()
	}
	return rows, err
}

func TestRepairConcurrentActionAndRetry(t *testing.T) {
	ctx := context.Background()
	reader := &interleavedStats{fakeActionStats: newFakeActionStats()}
	reader.set(11, 10, 8)
	c, _ := newActionTestCache(t, WithActionStatsReader(reader))
	now := time.Now()
	c.now = func() time.Time { return now }
	advance := func() error {
		now = now.Add(2 * repairDelay)
		return c.repairDue(ctx)
	}
	counts := func(likes, saves, queued int64) {
		t.Helper()
		n, s, err := c.sumActionCounts(ctx, 11)
		if err != nil || n != likes || s != saves {
			t.Fatalf("counts=%d/%d want %d/%d err=%v", n, s, likes, saves, err)
		}
		if q, err := c.client.ZCard(ctx, dirtyActions).Result(); err != nil || q != queued {
			t.Fatalf("queued=%d want %d err=%v", q, queued, err)
		}
	}
	change := func(kind dom.ActionType, active bool) dom.ActionChange {
		t.Helper()
		r, err := c.SetActionState(ctx, 7, 11, kind, active)
		if err != nil {
			t.Fatal(err)
		}
		return dom.ActionChange{UserID: 7, ActionType: kind, Active: active, Version: r.Version}
	}
	commit := func(ch dom.ActionChange) {
		t.Helper()
		if err := c.ActionsCommitted(ctx, 11, []dom.ActionChange{ch}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 32; i++ {
		active := i%2 == 0
		delta := int64(0)
		if active {
			delta = 1
		}
		like := change(dom.ActionLike, active)
		priorSaves := int64(8)
		if i > 0 {
			priorSaves = 9 - delta
		}
		reader.set(11, 10+delta, priorSaves)
		commit(like)
		var save dom.ActionChange
		reader.afterRead = func() { save = change(dom.ActionSave, active) }
		if err := advance(); err != nil {
			t.Fatal(err)
		}
		// WATCH must reject the stale reset and retain the newly queued version.
		counts(10+delta, 8+delta, 1)
		commit(like)
		if err := advance(); err != nil {
			t.Fatal(err)
		}
		counts(10+delta, 8+delta, 1)
		reader.set(11, 10+delta, 8+delta)
		commit(save)
		reader.fail = true
		if err := advance(); err == nil {
			t.Fatal("expected stats read failure")
		}
		counts(10+delta, 8+delta, 1)
		reader.fail = false
		if err := advance(); err != nil {
			t.Fatal(err)
		}
		counts(10+delta, 8+delta, 0)
	}
}
