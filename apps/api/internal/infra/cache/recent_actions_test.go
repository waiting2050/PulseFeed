package cache

import (
	"context"
	"testing"
	"time"

	domfeed "pulsefeed/internal/domain/feed"
	dom "pulsefeed/internal/domain/interaction"
)

func TestRecentActionsBeforeWorkerCommit(t *testing.T) {
	ctx := context.Background()
	reader := newFakeActionStats()
	reader.set(11, 0, 0)
	c, _ := newActionTestCache(t, WithActionStatsReader(reader))
	saved, err := c.SetActionState(ctx, 7, 11, dom.ActionSave, true)
	if err != nil {
		t.Fatal(err)
	}
	check := func(viewer int64, version int64, want bool, count int64) {
		t.Helper()
		row := &domfeed.FeedEntry{ClipID: 11, Stats: domfeed.EntryStats{SaveCount: 1, LikeCount: 9}, Viewer: domfeed.ViewerState{Saved: true, SaveVersion: version}}
		if err := c.OverlayRecentActions(ctx, viewer, []*domfeed.FeedEntry{row}); err != nil {
			t.Fatal(err)
		}
		if row.Viewer.Saved != want || row.Stats.SaveCount != count || row.Stats.LikeCount != 9 {
			t.Fatalf("wrong overlay %+v", row)
		}
	}
	canceled, err := c.SetActionState(ctx, 7, 11, dom.ActionSave, false)
	if err != nil {
		t.Fatal(err)
	}
	check(7, saved.Version, false, 0)
	check(7, canceled.Version+1, true, 1)
	check(8, saved.Version, true, 1)
	c.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	check(7, saved.Version, true, 1)
}
