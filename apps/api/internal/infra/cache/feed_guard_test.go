// feed_guard_test.go 验证 following/hot 请求级限流：窗口内放行、超限拒绝并带剩余时长、Redis 故障 fail-open。
package cache

import (
	"context"
	"testing"
	"time"
)

// TestFeedGuardAllowThenReject 验证固定窗口计数：达到阈值后拒绝，并返回窗口剩余 TTL。
func TestFeedGuardAllowThenReject(t *testing.T) {
	cache, _ := newFaultTestCache(t)
	guard := NewFeedGuard(cache.client)
	ctx := context.Background()

	for i := 0; i < feedUserLimit; i++ {
		allowed, _, err := guard.AllowUser(ctx, 7)
		if err != nil || !allowed {
			t.Fatalf("第 %d 次请求应放行: allowed=%v err=%v", i+1, allowed, err)
		}
	}
	allowed, retryAfter, err := guard.AllowUser(ctx, 7)
	if err != nil {
		t.Fatalf("超限不应返回错误: %v", err)
	}
	if allowed {
		t.Fatal("超过窗口阈值应拒绝")
	}
	if retryAfter <= 0 {
		t.Fatalf("拒绝时应返回正的建议等待时长，实际 %v", retryAfter)
	}
}

func TestFeedGuardRepairsCounterWithoutExpiration(t *testing.T) {
	cache, server := newFaultTestCache(t)
	guard := NewFeedGuard(cache.client)
	ctx := context.Background()
	key := feedUserKeyPrefix + "7"
	if err := cache.client.Set(ctx, key, feedUserLimit, 0).Err(); err != nil {
		t.Fatal(err)
	}

	allowed, retryAfter, err := guard.AllowUser(ctx, 7)
	if err != nil || allowed || retryAfter != feedWindow {
		t.Fatalf("修复后应保留计数并设置窗口: allowed=%v retryAfter=%v err=%v", allowed, retryAfter, err)
	}
	server.FastForward(10 * time.Second)
	allowed, retryAfter, err = guard.AllowUser(ctx, 7)
	if err != nil || allowed || retryAfter != feedWindow-10*time.Second {
		t.Fatalf("后续请求不应延长窗口: allowed=%v retryAfter=%v err=%v", allowed, retryAfter, err)
	}
	server.FastForward(feedWindow - 10*time.Second)
	if allowed, _, err := guard.AllowUser(ctx, 7); err != nil || !allowed {
		t.Fatalf("过期后应重新计数: allowed=%v err=%v", allowed, err)
	}
}

// TestFeedGuardFailOpen 验证 Redis 不可用时放行并返回错误，由调用方 fail-open 并计指标。
func TestFeedGuardFailOpen(t *testing.T) {
	cache, server := newFaultTestCache(t)
	guard := NewFeedGuard(cache.client)
	server.Close()

	allowed, _, err := guard.AllowIP(context.Background(), "1.2.3.4")
	if !allowed || err == nil {
		t.Fatalf("Redis 故障应 fail-open 并返回错误: allowed=%v err=%v", allowed, err)
	}

	// 未配置 Redis 时直接放行。
	if allowed, _, err := NewFeedGuard(nil).AllowUser(context.Background(), 7); !allowed || err != nil {
		t.Fatalf("未配置 Redis 应直接放行: allowed=%v err=%v", allowed, err)
	}
}
