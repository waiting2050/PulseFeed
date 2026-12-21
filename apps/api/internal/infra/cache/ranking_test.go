package cache

import (
	"context"
	"testing"
	"time"

	dom "pulsefeed/internal/domain/recommendation"
)

func TestRankingIsolationAndExpiry(t *testing.T) {
	c, server := newActionTestCache(t)
	ctx := context.Background()
	at := time.Now()
	if err := c.SaveRanking(ctx, 7, at, []dom.RankedClip{{ClipID: 42}}); err != nil {
		t.Fatal(err)
	}
	check := func(viewer int64, snapshot time.Time, want int) {
		t.Helper()
		rows, err := c.ReadRanking(ctx, viewer, snapshot)
		if err != nil || len(rows) != want || (want == 1 && rows[0].ClipID != 42) {
			t.Fatalf("viewer=%d rows=%v err=%v", viewer, rows, err)
		}
	}
	check(8, at, 0)
	check(7, at.Add(time.Nanosecond), 0)
	server.FastForward(9 * time.Minute)
	check(7, at, 1)
	server.FastForward(2 * time.Minute)
	check(7, at, 0)
}
