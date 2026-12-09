package appfeed_test

import (
	"context"
	"errors"
	"testing"
	"time"

	appfeed "pulsefeed/internal/application/feed"
	domfeed "pulsefeed/internal/domain/feed"
)

type blockingLatestRepo struct {
	*feedFakeRepo
	started chan struct{}
	release chan struct{}
	err     error
}

func (r *blockingLatestRepo) ListLatestPage(ctx context.Context, _ *domfeed.Cursor, _ int) ([]*domfeed.FeedEntry, error) {
	close(r.started)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-r.release:
		return nil, r.err
	}
}

func TestFeedDatabaseLimitCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	repo := &blockingLatestRepo{
		feedFakeRepo: newFeedFakeRepo(3),
		started:      make(chan struct{}),
		release:      make(chan struct{}),
	}
	limited := appfeed.LimitDatabaseReads(repo, 1)
	queryCtx, cancelQuery := context.WithCancel(ctx)
	defer cancelQuery()
	finished := make(chan error, 1)

	canceledCtx, cancelRequest := context.WithCancel(ctx)
	cancelRequest()
	if _, err := limited.ListLatestPage(canceledCtx, nil, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request with a free slot returned %v", err)
	}
	select {
	case <-repo.started:
		t.Fatal("canceled request reached the repository")
	default:
	}

	go func() {
		_, err := limited.ListLatestPage(queryCtx, nil, 1)
		finished <- err
	}()
	select {
	case <-repo.started:
	case <-ctx.Done():
		t.Fatal("database query did not start")
	}

	if _, err := limited.ListLatestPage(canceledCtx, nil, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request with no free slot returned %v", err)
	}
	cancelQuery()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled database query returned %v", err)
		}
	case <-ctx.Done():
		t.Fatal("database query did not return after cancellation")
	}

	if _, err := limited.ListHotPage(ctx, nil, 1); err != nil {
		t.Fatalf("canceled query did not release its slot: %v", err)
	}
}

func TestFeedDatabaseLimitSharedAcrossScenesDuringRedisFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	repo := &blockingLatestRepo{
		feedFakeRepo: newFeedFakeRepo(3),
		started:      make(chan struct{}),
		release:      make(chan struct{}),
		err:          errors.New("database query failed"),
	}
	redisErr := errors.New("redis down")
	_, followingCache := newFollowingFaultFixture()
	svc := appfeed.New(appfeed.LimitDatabaseReads(repo, 1),
		appfeed.WithHotStrategy(&fakeHotCache{err: redisErr}),
		appfeed.WithFollowingStrategy(followingCache),
		appfeed.WithFeedRateLimiter(&fakeFeedLimiter{ipErr: redisErr, userErr: redisErr}),
	)
	finished := make(chan error, 1)
	go func() {
		_, err := svc.GetFeed(ctx, &appfeed.FeedRequest{Scene: "latest"})
		finished <- err
	}()
	select {
	case <-repo.started:
	case <-ctx.Done():
		t.Fatal("latest 回源未开始")
	}

	hot := &appfeed.FeedRequest{Scene: "hot"}
	following := &appfeed.FeedRequest{Scene: "following", ViewerID: 5}
	for _, req := range []*appfeed.FeedRequest{hot, following} {
		if _, err := svc.GetFeed(ctx, req); !errors.Is(err, domfeed.ErrFeedDatabaseBusy) {
			t.Fatalf("%s 应在名额满时立即返回: %v", req.Scene, err)
		}
	}

	close(repo.release)
	if err := <-finished; !errors.Is(err, repo.err) {
		t.Fatalf("应透传查询错误: %v", err)
	}
	if _, err := svc.GetFeed(ctx, hot); err != nil {
		t.Fatalf("查询失败也应归还名额: %v", err)
	}
}
