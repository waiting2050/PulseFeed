// redis.go 构造 go-redis/v9 客户端；空 addr 视为禁用缓存并返回 nil（降级开关）。
package cache

import (
	"time"

	"pulsefeed/internal/infra/config"

	"github.com/redis/go-redis/v9"
)

// New 按配置创建 Redis 客户端；cfg.Addr 为空时返回 nil，调用方按禁用缓存处理。
// 返回 nil 不视为错误：缓存是可选加速层，缺失时业务链路走 DB 降级。
func New(cfg config.RedisConfig) *redis.Client {
	if cfg.Addr == "" {
		return nil
	}
	return redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
		// 一次互动可能依次访问拒绝名单、限流、状态和热度。限制单次建连等待，
		// 避免故障时每一步都重复拨号，或自动重放执行结果未知的写命令。
		DialTimeout: 300 * time.Millisecond,
		MaxRetries:  -1,
	})
}
