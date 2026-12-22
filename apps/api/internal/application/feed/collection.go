package appfeed

import (
	"context"
	"errors"
	"time"

	domfeed "pulsefeed/internal/domain/feed"
)

type CollectionReader interface {
	CollectionIDs(context.Context, int64, string, string, *time.Time, *domfeed.Cursor) ([]int64, *domfeed.Cursor, error)
}

func WithCollections(r CollectionReader) Option {
	return func(s *Service) { s.collections = r }
}

func (s *Service) Collection(ctx context.Context, viewer int64, kind, q, token string, days int) ([]*domfeed.FeedEntry, string, error) {
	if s.collections == nil || viewer <= 0 {
		return nil, "", errors.New("collection unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cursor, legacy, err := s.decodeCursor(token)
	if err != nil || legacy || (cursor != nil && (cursor.Collection != kind || cursor.ClipID <= 0 || cursor.PublishedAt.IsZero())) {
		return nil, "", domfeed.ErrInvalidCursor
	}
	var since *time.Time
	if days > 0 {
		now := time.Now()
		if cursor != nil {
			if cursor.SnapshotAt == nil {
				return nil, "", domfeed.ErrInvalidCursor
			}
			now = *cursor.SnapshotAt
		}
		start := now.Add(-time.Duration(days) * 24 * time.Hour)
		since = &start
	}
	ids, next, err := s.collections.CollectionIDs(ctx, viewer, kind, q, since, cursor)
	if next != nil && since != nil {
		snapshot := since.Add(time.Duration(days) * 24 * time.Hour)
		next.SnapshotAt = &snapshot
	}
	if err != nil {
		return nil, "", err
	}
	cards, err := s.Cards(ctx, viewer, ids)
	return cards, s.encodeCursor(next), err
}

// Cards 只读取可见作品，并与 Feed 共用作者资料、关注和互动状态的组装逻辑。
func (s *Service) Cards(ctx context.Context, viewer int64, ids []int64) ([]*domfeed.FeedEntry, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	cards, err := s.repo.BatchGetEntries(ctx, ids)
	if err != nil || len(cards) == 0 {
		return nil, err
	}
	stats, err := s.repo.BatchGetStats(ctx, ids)
	if err != nil {
		return nil, err
	}
	entries := make([]*domfeed.FeedEntry, 0, len(ids))
	for _, id := range ids {
		if card := cards[id]; card != nil {
			item := *card
			if counts := stats[id]; counts != nil {
				item.Stats = *counts
			}
			entries = append(entries, &item)
		}
	}
	return s.assembleFeedEntries(ctx, "", viewer, entries)
}
