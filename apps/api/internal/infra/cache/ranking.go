package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	dom "pulsefeed/internal/domain/recommendation"
)

func rankKey(viewer int64, at time.Time) string {
	return fmt.Sprintf("%s:rank:%d:%d", keyPrefix, viewer, at.UnixNano())
}

// 每次首屏只保存至多 500 个排序条目，不缓存作品正文或用户互动状态。
func (c *FeedCache) SaveRanking(ctx context.Context, viewer int64, at time.Time, ranked []dom.RankedClip) error {
	if !c.Enabled() {
		return errors.New("ranking cache disabled")
	}
	data, err := json.Marshal(ranked)
	if err != nil {
		return err
	}
	return c.client.Set(ctx, rankKey(viewer, at), data, 10*time.Minute).Err()
}

func (c *FeedCache) ReadRanking(ctx context.Context, viewer int64, at time.Time) ([]dom.RankedClip, error) {
	if !c.Enabled() {
		return nil, nil
	}
	data, err := c.client.Get(ctx, rankKey(viewer, at)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ranked []dom.RankedClip
	if err := json.Unmarshal(data, &ranked); err != nil {
		return nil, err
	}
	return ranked, nil
}
