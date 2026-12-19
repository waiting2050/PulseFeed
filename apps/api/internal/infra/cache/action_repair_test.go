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
