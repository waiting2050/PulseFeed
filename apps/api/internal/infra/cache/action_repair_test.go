package cache

import (
	"context"
	dom "pulsefeed/internal/domain/interaction"
	"testing"
	"time"
)

func TestUndoOnlyOwnVersion(t *testing.T) {
	c, _ := newActionTestCache(t)
	ctx := context.Background()
	change := func(active bool) (dom.ActionChange, dom.ActionUndo) {
		r, err := c.SetActionState(ctx, 7, 11, dom.ActionLike, active)
		if err != nil {
			t.Fatal(err)
		}
		return dom.ActionChange{UserID: 7, ActionType: dom.ActionLike, Active: active, Version: r.Version}, r.Undo
	}
	first, undo := change(true)
	if err := c.UndoAction(ctx, 11, first, undo); err != nil {
		t.Fatal(err)
	}
	if n, _, err := c.sumActionCounts(ctx, 11); err != nil || n != 0 {
		t.Fatalf("rollback count=%d err=%v", n, err)
	}
	if c.client.Exists(ctx, actionStateKey(11, 7, dom.ActionLike)).Val() != 0 {
		t.Fatal("stale state")
	}
	second, _ := change(true)
	cancel, reverse := change(false)
	if err := c.UndoAction(ctx, 11, cancel, reverse); err != nil {
		t.Fatal(err)
	}
	if err := c.UndoAction(ctx, 11, cancel, reverse); err != nil {
		t.Fatal(err)
	}
	newer, _ := change(true)
	if err := c.UndoAction(ctx, 11, second, undo); err != nil {
		t.Fatal(err)
	}
	if n, _, err := c.sumActionCounts(ctx, 11); err != nil || n != 1 {
		t.Fatalf("duplicate or stale rollback count=%d err=%v", n, err)
	}
	if err := c.ActionsCommitted(ctx, 11, []dom.ActionChange{newer}); err != nil {
		t.Fatal(err)
	}
	if c.client.Get(ctx, actionStateKey(11, 7, dom.ActionLike)).Val() != "1" {
		t.Fatal("newer state lost")
	}
}

func TestRepairWaitsForDBCommit(t *testing.T) {
	ctx := context.Background()
	reader := newFakeActionStats()
	reader.set(11, 10, 8)
	c, _ := newActionTestCache(t, WithActionStatsReader(reader))
	now := time.Now()
	c.now = func() time.Time { return now }
	r, err := c.SetActionState(ctx, 1, 11, dom.ActionLike, true)
	if err != nil {
		t.Fatal(err)
	}
	advance := func(want int64) {
		now = now.Add(2 * repairDelay)
		if err := c.repairDue(ctx); err != nil {
			t.Fatal(err)
		}
		if n, s, err := c.sumActionCounts(ctx, 11); err != nil || n != want || s != 8 {
			t.Fatalf("got %d/%d want %d/8: %v", n, s, want, err)
		}
	}
	advance(11)
	reader.set(11, 15, 8)
	if err := c.ActionsCommitted(ctx, 11, []dom.ActionChange{{UserID: 1, ActionType: dom.ActionLike, Version: r.Version}}); err != nil {
		t.Fatal(err)
	}
	advance(15)
	if c.client.ZCard(ctx, dirtyActions).Val() != 0 {
		t.Fatal("repair still queued")
	}
}

type restoredAction struct{}

func (restoredAction) LoadAction(context.Context, int64, int64, dom.ActionType) (bool, int64, error) {
	return true, 4000000000000000000, nil
}
func TestExpiredActionRestoresVersionAndState(t *testing.T) {
	c, server := newActionTestCache(t, WithActionReader(restoredAction{}))
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		r, err := c.SetActionState(ctx, 7, 11, dom.ActionLike, true)
		if err != nil || r.Changed || r.Version <= 4000000000000000000 || r.Undo.Delta != 0 {
			t.Fatalf("restore: %+v %v", r, err)
		}
		again, err := c.SetActionState(ctx, 7, 11, dom.ActionLike, true)
		if err != nil || again.Changed || again.Version <= r.Version {
			t.Fatalf("repeat: %+v %v", again, err)
		}
		server.FastForward(actionStateTTL + time.Second)
		k := actionStateKey(11, 7, dom.ActionLike)
		if server.Exists(k) || server.Exists(k+":version") {
			t.Fatal("state not expired")
		}
	}
}

func TestFallbackRepairPreservesNewerIntent(t *testing.T) {
	ctx := context.Background()
	reader := newFakeActionStats()
	reader.set(11, 0, 0)
	c, _ := newActionTestCache(t, WithActionStatsReader(reader))
	a, err := c.SetActionState(ctx, 7, 11, dom.ActionLike, true)
	if err != nil {
		t.Fatal(err)
	}
	ch := dom.ActionChange{UserID: 7, ActionType: dom.ActionLike, Version: a.Version}
	if err := c.ActionsCommitted(ctx, 11, []dom.ActionChange{ch}); err != nil {
		t.Fatal(err)
	}
	ch.Version++
	if err := c.RepairFallback(ctx, 11, ch); err != nil {
		t.Fatal(err)
	}
	b, err := c.SetActionState(ctx, 8, 11, dom.ActionLike, true)
	if err != nil || b.LikeCount != 1 {
		t.Fatalf("stale count %+v %v", b, err)
	}
	newer, err := c.SetActionState(ctx, 7, 11, dom.ActionLike, true)
	if err != nil || !newer.Changed {
		t.Fatalf("stale user %+v %v", newer, err)
	}
	if err := c.RepairFallback(ctx, 11, ch); err != nil {
		t.Fatal(err)
	}
	again, err := c.SetActionState(ctx, 7, 11, dom.ActionLike, true)
	if err != nil || again.Changed {
		t.Fatalf("newer intent overwritten %+v %v", again, err)
	}
}
func TestRankSnapshotStable(t *testing.T) {
	now := time.Now()
	c, _ := newHotTestCache(t, func() time.Time { return now })
	ctx := context.Background()
	if err := c.RecordHotScore(ctx, 1, 3); err != nil {
		t.Fatal(err)
	}
	_, at, err := c.HotSnapshot(ctx, nil)
	if err != nil || at == nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if err := c.RecordHotScore(ctx, 2, 8); err != nil {
		t.Fatal(err)
	}
	old, _, err := c.HotSnapshot(ctx, at)
	if err != nil || len(old) != 1 || old[0].ClipID != 1 {
		t.Fatalf("snapshot changed %+v %v", old, err)
	}
}
