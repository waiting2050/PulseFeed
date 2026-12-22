package appfeed

import (
	"context"
	"errors"
	"time"

	domfeed "pulsefeed/internal/domain/feed"
)

type CollectionReader interface {
	CollectionIDs(context.Context, int64, string, string) ([]int64, error)
}

func WithCollections(r CollectionReader) Option {
	return func(s *Service) { s.collections = r }
}

func (s *Service) Collection(ctx context.Context, viewer int64, kind, q string) ([]*domfeed.FeedEntry, error) {
	if s.collections == nil || viewer <= 0 {
		return nil, errors.New("collection unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ids, err := s.collections.CollectionIDs(ctx, viewer, kind, q)
	if err != nil {
		return nil, err
	}
	return s.Cards(ctx, viewer, ids)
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
