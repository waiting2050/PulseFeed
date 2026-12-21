package cache

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// 同时给历史上没有过期时间的计数键补上窗口。
var incrementWindowScript = redis.NewScript(`
local count = redis.call('INCR', KEYS[1])
if redis.call('TTL', KEYS[1]) == -1 then
    redis.call('EXPIRE', KEYS[1], ARGV[1])
end
return count
`)

func incrementWindow(ctx context.Context, client *redis.Client, key string, window time.Duration) (int64, error) {
	return incrementWindowScript.Run(ctx, client, []string{key}, int(window/time.Second)).Int64()
}
