package cache

import (
	"context"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	domfeed "pulsefeed/internal/domain/feed"
	dom "pulsefeed/internal/domain/interaction"
)

// OverlayRecentActions 桥接 Redis 确认与 Worker 提交之间的窗口。
// 先批量筛出最近一分钟的行为，避免为整页无互动作品读取全部计数分片。
func (c *FeedCache) OverlayRecentActions(ctx context.Context, viewer int64, items []*domfeed.FeedEntry) error {
	if !c.Enabled() || viewer <= 0 || len(items) == 0 {
		return nil
	}
	kinds := []dom.ActionType{dom.ActionLike, dom.ActionSave}
	keys := make([]string, 0, len(items)*2)
	for _, item := range items {
		for _, kind := range kinds {
			keys = append(keys, actionStateKey(item.ClipID, viewer, kind)+":version")
		}
	}
	versions, err := c.client.MGet(ctx, keys...).Result()
	if err != nil {
		return err
	}
	type read struct {
		state, shards  *redis.SliceCmd
		base           *redis.StringCmd
		active         *bool
		count, version *int64
	}
	var reads []read
	cutoff := c.clock().Add(-time.Minute).UnixNano()
	// 一个事务内重读状态、版本、基线及增量，防止对账或取消操作穿插。
	_, err = c.client.TxPipelined(ctx, func(p redis.Pipeliner) error {
		for i, v := range versions {
			if v == nil || parseCountValue(v) < cutoff {
				continue
			}
			item, kind := items[i/2], kinds[i%2]
			active, count, version, field := &item.Viewer.Liked, &item.Stats.LikeCount, &item.Viewer.LikeVersion, actionBaseFieldLike
			if kind == dom.ActionSave {
				active, count, version, field = &item.Viewer.Saved, &item.Stats.SaveCount, &item.Viewer.SaveVersion, actionBaseFieldSave
			}
			if parseCountValue(v) < *version {
				continue
			}
			shards := make([]string, actionShardCount)
			for j := range shards {
				shards[j] = actionCountKey(item.ClipID, j, kind)
			}
			reads = append(reads, read{
				state:  p.MGet(ctx, actionStateKey(item.ClipID, viewer, kind), keys[i]),
				base:   p.HGet(ctx, actionBaseKey(item.ClipID), field),
				shards: p.MGet(ctx, shards...), active: active, count: count, version: version,
			})
		}
		return nil
	})
	if err != nil && err != redis.Nil {
		return err
	}
	for _, r := range reads {
		pair := r.state.Val()
		if len(pair) != 2 || (pair[0] != "0" && pair[0] != "1") {
			continue
		}
		version := parseCountValue(pair[1])
		if version < cutoff || version < *r.version {
			continue
		}
		if version > *r.version {
			*r.active = pair[0] == "1"
			*r.version = version
		}
		total, e := strconv.ParseInt(r.base.Val(), 10, 64)
		if e != nil || r.shards.Err() != nil {
			continue
		}
		for _, delta := range r.shards.Val() {
			total += parseCountValue(delta)
		}
		*r.count = max(0, total)
	}
	return nil
}
