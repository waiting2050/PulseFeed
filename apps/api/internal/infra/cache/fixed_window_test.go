package cache

import (
	"context"
	"testing"
	"time"
)

func TestGuardRepairsMissingExpiry(t *testing.T) {
	cache, server := newFaultTestCache(t)
	ctx := context.Background()
	interaction := NewInteractionGuard(cache.client)
	guards := map[string]func(context.Context, string, int) (bool, error){
		"login":   NewLoginGuard(cache.client).allow,
		"refresh": NewRefreshGuard(cache.client).allow,
		"interaction": func(ctx context.Context, key string, limit int) (bool, error) {
			ok, _, err := interaction.allow(ctx, key, limit)
			return ok, err
		},
	}
	for name, allow := range guards {
		t.Run(name, func(t *testing.T) {
			// Simulate a crash after INCR but before EXPIRE in an older instance.
			if err := server.Set(name, "1"); err != nil {
				t.Fatal(err)
			}
			check := func(want bool, ttl time.Duration) {
				t.Helper()
				ok, err := allow(ctx, name, 1)
				if err != nil || ok != want || server.TTL(name) != ttl {
					t.Fatalf("allowed=%v ttl=%v err=%v, want %v %v", ok, server.TTL(name), err, want, ttl)
				}
			}
			check(false, time.Minute)
			server.FastForward(20 * time.Second)
			check(false, 40*time.Second)
			server.FastForward(40 * time.Second)
			check(true, time.Minute)
		})
	}
}
