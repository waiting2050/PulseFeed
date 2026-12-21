package appfeed_test

import (
	"context"
	appfeed "pulsefeed/internal/application/feed"
	domfeed "pulsefeed/internal/domain/feed"
	"testing"
	"time"
)

type sparseInboxCache struct{ *followingFaultCache }

func (c sparseInboxCache) ListInbox(_ context.Context, _ int64, after *domfeed.Cursor, limit int) ([]domfeed.InboxEntry, error) {
	if after != nil {
		return nil, nil
	}
	return c.inbox, nil
}
func TestRegressionFollowing(t *testing.T) {
	r := newFallbackFollowingRepo(5)
	c := sparseInboxCache{&followingFaultCache{}}
	for _, e := range r.page {
		r.cards[e.ClipID] = e
		if e.ClipID == 5 || e.ClipID == 3 {
			c.inbox = append(c.inbox, domfeed.InboxEntry{ClipID: e.ClipID, CreatorID: e.CreatorID, PublishedAt: e.PublishedAt})
		}
	}
	s := appfeed.New(r, appfeed.WithFollowingStrategy(c))
	p, err := s.GetFeed(context.Background(), &appfeed.FeedRequest{Scene: "following", ViewerID: 5, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, e := range p.Items {
		ids = append(ids, e.ClipID)
	}
	t.Logf("DB=[5 4 3 2 1], inbox=[5 3], emitted=%v, has_more=%t", ids, p.HasMore)
	if len(ids) != 5 || ids[1] != 4 {
		t.Error("missing item 4")
	}
}
func TestRegressionLatest(t *testing.T) {
	for _, same := range []bool{true, false} {
		r := newFeedFakeRepo(50)
		c := newFeedFakeCache(true)
		s := appfeed.New(r, appfeed.WithFeedCache(c))
		for i := int64(1); i <= 64; i++ {
			v := i
			if same {
				v = 1
			}
			_, err := s.GetFeed(context.Background(), &appfeed.FeedRequest{Scene: "latest", ViewerID: v, Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
		}
		if r.listCalls != 1 {
			t.Errorf("latest calls=%d", r.listCalls)
		}
		t.Logf("64 sequential logged-in calls, same user=%t, latest queries=%d, creator=%d, follows=%d, viewer=%d", same, r.listCalls, r.profileCalls, r.followCalls, r.viewerCalls)
	}
}

type decayingHotRepo struct {
	*feedFakeRepo
	now time.Time
}

func (r *decayingHotRepo) ListHotPage(_ context.Context, after *domfeed.Cursor, n int) ([]*domfeed.FeedEntry, error) {
	now := r.now
	if after != nil && after.SnapshotAt != nil {
		now = *after.SnapshotAt
	}
	var rows []*domfeed.FeedEntry
	for _, c := range r.entries {
		item := *c
		item.Score = domfeed.ScoreHot(domfeed.EntryStats{LikeCount: 10}, c.PublishedAt, now)
		if after == nil || after.ClipID == 0 || item.Score < after.Score || (item.Score == after.Score && item.ClipID < after.ClipID) {
			rows = append(rows, &item)
		}
		if len(rows) >= n {
			break
		}
	}
	return rows, nil
}
func TestRegressionHot(t *testing.T) {
	r := &decayingHotRepo{feedFakeRepo: newFeedFakeRepo(5), now: time.Date(2026, 3, 1, 19, 0, 0, 0, time.UTC)}
	s := appfeed.New(r, appfeed.WithHotStrategy(nil))
	req := &appfeed.FeedRequest{Scene: "hot", Limit: 1}
	var ids []int64
	for i := 0; i < 3; i++ {
		p, err := s.GetFeed(context.Background(), req)
		if err != nil || len(p.Items) != 1 {
			t.Fatal(err)
		}
		ids = append(ids, p.Items[0].ClipID)
		req.Cursor = p.NextCursor
		r.now = r.now.Add(time.Second)
	}
	t.Logf("hot score model, 3 pages 1s apart, emitted=%v", ids)
	if ids[0] != 5 || ids[1] != 4 || ids[2] != 3 {
		t.Error("hot item repeated")
	}
}
