package appfeed

import (
	"context"

	domfeed "pulsefeed/internal/domain/feed"
)

const defaultDBReadConcurrency = 20

type limitedReadRepository struct {
	domfeed.Repository
	slots chan struct{}
}

// LimitDatabaseReads 为 Feed 读取服务限制同时进行的仓储调用数。
func LimitDatabaseReads(repo domfeed.Repository, maxConcurrent int) domfeed.Repository {
	if maxConcurrent <= 0 {
		maxConcurrent = defaultDBReadConcurrency
	}
	return &limitedReadRepository{Repository: repo, slots: make(chan struct{}, maxConcurrent)}
}

func withReadSlot[T any](ctx context.Context, slots chan struct{}, query func() (T, error)) (T, error) {
	var zero T
	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case slots <- struct{}{}:
		defer func() { <-slots }()
		// A free slot and cancellation can both be ready.
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		return query()
	default:
		return zero, domfeed.ErrFeedDatabaseBusy
	}
}

func (r *limitedReadRepository) ListLatestPage(ctx context.Context, cursor *domfeed.Cursor, limit int) ([]*domfeed.FeedEntry, error) {
	return withReadSlot(ctx, r.slots, func() ([]*domfeed.FeedEntry, error) {
		return r.Repository.ListLatestPage(ctx, cursor, limit)
	})
}

func (r *limitedReadRepository) ListFollowingPage(ctx context.Context, viewerID int64, cursor *domfeed.Cursor, limit int) ([]*domfeed.FeedEntry, error) {
	return withReadSlot(ctx, r.slots, func() ([]*domfeed.FeedEntry, error) {
		return r.Repository.ListFollowingPage(ctx, viewerID, cursor, limit)
	})
}

func (r *limitedReadRepository) ListHotPage(ctx context.Context, cursor *domfeed.Cursor, limit int) ([]*domfeed.FeedEntry, error) {
	return withReadSlot(ctx, r.slots, func() ([]*domfeed.FeedEntry, error) {
		return r.Repository.ListHotPage(ctx, cursor, limit)
	})
}

func (r *limitedReadRepository) ListFollowedCreators(ctx context.Context, viewerID int64) ([]*domfeed.FollowedCreator, error) {
	return withReadSlot(ctx, r.slots, func() ([]*domfeed.FollowedCreator, error) {
		return r.Repository.ListFollowedCreators(ctx, viewerID)
	})
}

func (r *limitedReadRepository) BatchGetEntries(ctx context.Context, clipIDs []int64) (map[int64]*domfeed.FeedEntry, error) {
	return withReadSlot(ctx, r.slots, func() (map[int64]*domfeed.FeedEntry, error) {
		return r.Repository.BatchGetEntries(ctx, clipIDs)
	})
}

func (r *limitedReadRepository) BatchGetStats(ctx context.Context, clipIDs []int64) (map[int64]*domfeed.EntryStats, error) {
	return withReadSlot(ctx, r.slots, func() (map[int64]*domfeed.EntryStats, error) {
		return r.Repository.BatchGetStats(ctx, clipIDs)
	})
}

func (r *limitedReadRepository) BatchGetViewerStates(ctx context.Context, viewerID int64, clipIDs []int64) (map[int64]*domfeed.ViewerState, error) {
	return withReadSlot(ctx, r.slots, func() (map[int64]*domfeed.ViewerState, error) {
		return r.Repository.BatchGetViewerStates(ctx, viewerID, clipIDs)
	})
}

func (r *limitedReadRepository) BatchGetCreatorProfiles(ctx context.Context, creatorIDs []int64) (map[int64]*domfeed.CreatorProfile, error) {
	return withReadSlot(ctx, r.slots, func() (map[int64]*domfeed.CreatorProfile, error) {
		return r.Repository.BatchGetCreatorProfiles(ctx, creatorIDs)
	})
}

func (r *limitedReadRepository) BatchGetFollowedCreatorIDs(ctx context.Context, viewerID int64, creatorIDs []int64) (map[int64]bool, error) {
	return withReadSlot(ctx, r.slots, func() (map[int64]bool, error) {
		return r.Repository.BatchGetFollowedCreatorIDs(ctx, viewerID, creatorIDs)
	})
}

type followingVerifier interface {
	FollowingPageMatches(context.Context, int64, *domfeed.Cursor, []*domfeed.FeedEntry) (bool, error)
}

func (r *limitedReadRepository) FollowingPageMatches(ctx context.Context, viewer int64, c *domfeed.Cursor, page []*domfeed.FeedEntry) (bool, error) {
	v, ok := r.Repository.(followingVerifier)
	if !ok {
		return true, nil
	}
	return withReadSlot(ctx, r.slots, func() (bool, error) { return v.FollowingPageMatches(ctx, viewer, c, page) })
}
