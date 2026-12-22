package appfeed_test

import (
	"context"
	"testing"

	appfeed "pulsefeed/internal/application/feed"
	domfeed "pulsefeed/internal/domain/feed"
)

type cardRepo struct{ *feedFakeRepo }

func (r cardRepo) BatchGetEntries(context.Context, []int64) (map[int64]*domfeed.FeedEntry, error) {
	return map[int64]*domfeed.FeedEntry{1: r.entries[1], 2: r.entries[0]}, nil
}
func (r cardRepo) BatchGetStats(context.Context, []int64) (map[int64]*domfeed.EntryStats, error) {
	return map[int64]*domfeed.EntryStats{1: {CommentCount: 4}}, nil
}
func TestCardDetails(t *testing.T) {
	r := cardRepo{newFeedFakeRepo(2)}
	r.profiles[1] = &domfeed.CreatorProfile{Nickname: "author"}
	r.viewerStates[7] = map[int64]*domfeed.ViewerState{1: {Liked: true}}
	r.followed[1] = true
	svc := appfeed.New(r)
	for _, viewer := range []int64{7, 0} {
		cards, err := svc.Cards(context.Background(), viewer, []int64{1, 99, 2})
		if err != nil || len(cards) != 2 || cards[0].ClipID != 1 || cards[1].ClipID != 2 {
			t.Fatalf("card order: %v %v", cards, err)
		}
		item := cards[0]
		if item.Creator.Nickname != "author" || item.Stats.CommentCount != 4 || item.Viewer.Liked != (viewer == 7) || item.Creator.Following != (viewer == 7) {
			t.Fatalf("bad detail for %d: %+v", viewer, item)
		}
	}
}
