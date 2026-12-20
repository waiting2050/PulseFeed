//go:build integration

package integration

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// Only installed on test clients. Prefix key arguments before Redis sees
// WATCH, Lua and pipeline commands; leave values and script bodies alone.
type redisScope string

func (s redisScope) DialHook(next redis.DialHook) redis.DialHook { return next }
func (s redisScope) scope(cmd redis.Cmder) {
	args := cmd.Args()
	start, end := 1, 2
	switch cmd.Name() {
	case "eval", "evalsha":
		if len(args) < 3 {
			return
		}
		n, ok := args[2].(int)
		if !ok {
			panic("unexpected redis script key count")
		}
		start, end = 3, 3+n
	case "mget", "del", "exists", "watch", "unlink":
		end = len(args)
	}
	for i := start; i < end && i < len(args); i++ {
		if k, ok := args[i].(string); ok && strings.HasPrefix(k, "pf:") {
			args[i] = string(s) + k
		}
	}
}
func (s redisScope) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error { s.scope(cmd); return next(ctx, cmd) }
}
func (s redisScope) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		for _, cmd := range cmds {
			s.scope(cmd)
		}
		return next(ctx, cmds)
	}
}

var redisScopeID atomic.Uint64

func scopedRedis(t *testing.T) (*redis.Client, func()) {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: envOr("PULSEFEED_IT_REDIS_ADDR", defaultRedis), DB: integrationRedisDB})
	prefix := fmt.Sprintf("it:%s:%d:", testSchema, redisScopeID.Add(1))
	client.AddHook(redisScope(prefix))
	cleanup := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		iter := client.Scan(ctx, 0, prefix+"*", 100).Iterator()
		var keys []string
		for iter.Next(ctx) {
			keys = append(keys, iter.Val())
		}
		if err := iter.Err(); err != nil {
			t.Error(err)
			return
		}
		if len(keys) > 0 {
			if err := client.Del(ctx, keys...).Err(); err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(func() { defer client.Close(); cleanup() })
	return client, cleanup
}

func TestRedisScopePreservesOtherClients(t *testing.T) {
	ctx := context.Background()
	a, clearA := scopedRedis(t)
	b, _ := scopedRedis(t)
	key := "pf:v1:scope:" + testSchema
	if err := a.Set(ctx, key, "pf:value", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if err := b.Set(ctx, key, "other", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if got, err := a.Get(ctx, key).Result(); err != nil || got != "pf:value" {
		t.Fatalf("value=%s error=%v", got, err)
	}
	clearA()
	if err := a.Get(ctx, key).Err(); err != redis.Nil {
		t.Fatal(err)
	}
	if got, err := b.Get(ctx, key).Result(); err != nil || got != "other" {
		t.Fatalf("unrelated value=%s error=%v", got, err)
	}
}
