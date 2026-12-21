package cache

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	dom "pulsefeed/internal/domain/interaction"
)

const dirtyActions = keyPrefix + ":action:reconcile"
const repairDelay = time.Minute

func pendingKey(id int64) string { return actionBaseKey(id) + ":pending" }
func pendingID(c dom.ActionChange) string {
	return fmt.Sprintf("%d:%s:%d", c.UserID, c.ActionType, c.Version)
}

// Preserve the version counter across rollback. A delayed failure must never undo a newer intent.
const undoAction = `
if not redis.call("ZSCORE",KEYS[4],ARGV[4]) then return 0 end
if redis.call("GET",KEYS[1]) ~= ARGV[1] then redis.call("ZREM",KEYS[4],ARGV[4]); return 0 end
if ARGV[2] == "" then redis.call("DEL",KEYS[2]) else redis.call("SET",KEYS[2],ARGV[2],"KEEPTTL") end
if ARGV[3] ~= "0" and redis.call("EXISTS",KEYS[3]) == 1 then redis.call("DECRBY",KEYS[3],ARGV[3]) end
redis.call("ZREM",KEYS[4],ARGV[4])
return 1
`

func (c *FeedCache) UndoAction(ctx context.Context, id int64, ch dom.ActionChange, old dom.ActionUndo) error {
	state := actionStateKey(id, ch.UserID, ch.ActionType)
	keys := []string{state + ":version", state, actionCountKey(id, actionShard(ch.UserID), ch.ActionType), pendingKey(id)}
	return c.client.Eval(ctx, undoAction, keys, ch.Version, old.Previous, old.Delta, pendingID(ch)).Err()
}

// Release only the exact versions committed in MySQL. The sentinel also
// invalidates a concurrent WATCH when a very late commit has no pending entry.
func (c *FeedCache) ActionsCommitted(ctx context.Context, id int64, changes []dom.ActionChange) error {
	if !c.Enabled() || len(changes) == 0 {
		return nil
	}
	members := make([]any, 0, len(changes))
	for _, ch := range changes {
		members = append(members, pendingID(ch))
	}
	pending := pendingKey(id)
	_, err := c.client.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.ZRem(ctx, pending, members...)
		p.ZAdd(ctx, pending, redis.Z{Score: 0, Member: "committed"})
		p.Expire(ctx, pending, actionCountTTL)
		p.ZAddNX(ctx, dirtyActions, redis.Z{Score: float64(c.clock().Add(repairDelay).Unix()), Member: id})
		return nil
	})
	return err
}

func (c *FeedCache) RunActionRepairs(ctx context.Context) {
	if !c.Enabled() || c.actionStats == nil {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			work, cancel := context.WithTimeout(ctx, 4*time.Second)
			if err := c.repairDue(work); err != nil && ctx.Err() == nil {
				log.Printf("action reconciliation: %v", err)
			}
			cancel()
		}
	}
}

func (c *FeedCache) repairDue(ctx context.Context) error {
	now := c.clock()
	ids, err := c.client.ZRangeByScore(ctx, dirtyActions, &redis.ZRangeBy{Min: "-inf", Max: strconv.FormatInt(now.Unix(), 10), Count: 100}).Result()
	if err != nil {
		return err
	}
	var first error
	for _, raw := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		id, e := strconv.ParseInt(raw, 10, 64)
		if e != nil {
			return e
		}
		// Lease instead of removing work before the database read. A crash leaves it eligible again.
		ok, e := c.client.Eval(ctx, `local s=redis.call("ZSCORE",KEYS[1],ARGV[1])
 if not s or tonumber(s)>tonumber(ARGV[2]) then return 0 end
 redis.call("ZADD",KEYS[1],ARGV[3],ARGV[1]); return 1`, []string{dirtyActions}, raw, now.Unix(), now.Add(repairDelay).Unix()).Int()
		if e != nil {
			return e
		}
		if ok == 0 {
			continue
		}
		if e = c.repairClip(ctx, id); e != nil && !errors.Is(e, redis.TxFailedErr) && first == nil {
			first = e
		}
	}
	return first
}

func (c *FeedCache) repairClip(ctx context.Context, id int64) error {
	pending, base := pendingKey(id), actionBaseKey(id)
	keys := []string{pending, base}
	for _, kind := range []dom.ActionType{dom.ActionLike, dom.ActionSave} {
		for i := 0; i < actionShardCount; i++ {
			keys = append(keys, actionCountKey(id, i, kind))
		}
	}
	if err := c.client.ZRemRangeByScore(ctx, pending, "-inf", strconv.FormatInt(c.clock().Add(-time.Hour).Unix()-1, 10)).Err(); err != nil {
		return err
	}
	return c.client.Watch(ctx, func(tx *redis.Tx) error {
		// Abandoned deliveries cannot block repair indefinitely. A later commit schedules a fresh check.
		n, err := tx.ZCount(ctx, pending, strconv.FormatInt(c.clock().Add(-time.Hour).Unix(), 10), "+inf").Result()
		if err != nil || n != 0 {
			return err
		}
		if c.actionStats == nil {
			return errors.New("missing action stats reader")
		}
		stats, err := c.loadActionStats(ctx, id)
		if err != nil {
			return err
		}
		_, err = tx.TxPipelined(ctx, func(p redis.Pipeliner) error {
			p.Del(ctx, keys...)
			p.HSet(ctx, base, actionBaseFieldLike, stats.LikeCount, actionBaseFieldSave, stats.SaveCount)
			p.Expire(ctx, base, actionCountTTL)
			p.Del(ctx, statsKey(id))
			p.ZRem(ctx, dirtyActions, id)
			return nil
		})
		return err
	}, keys...)
}

// RepairFallback 按十进制版本比较，保留尚未落库的更新操作。
// 即使已有更新版本，也需要重新核对整个作品的计数。
func (c *FeedCache) RepairFallback(ctx context.Context, id int64, ch dom.ActionChange) error {
	state := actionStateKey(id, ch.UserID, ch.ActionType)
	target := "0"
	if ch.Active {
		target = "1"
	}
	err := c.client.Eval(ctx, `
 local old=redis.call("GET",KEYS[1])
 local v=ARGV[1]
 if not old or #old<#v or (#old==#v and old<=v) then
 redis.call("SET",KEYS[1],v,"EX",ARGV[3])
 redis.call("SET",KEYS[2],ARGV[2],"EX",ARGV[3])
 end
 redis.call("ZADD",KEYS[3],0,ARGV[4])
 return 1
 `, []string{state + ":version", state, dirtyActions}, ch.Version, target, int(actionStateTTL/time.Second), id).Err()
	if err != nil {
		return err
	}
	return c.repairClip(ctx, id)
}
