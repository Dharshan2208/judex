package limiter

import (
	"context"
	"testing"
	"time"

	"github.com/Dharshan2208/judex/tests"
)

func TestRedisManagerAllow(t *testing.T) {
	mr, client := tests.NewMiniRedisClient(t)
	now := time.Unix(1700000000, 0)
	mgr := NewRedisManager(client, 2, 1)
	mgr.now = func() time.Time { return now }

	ctx := context.Background()

	allowed, err := mgr.Allow(ctx, "1.2.3.4")
	if err != nil || !allowed {
		t.Fatalf("expected 1st request allowed, got allowed=%v err=%v", allowed, err)
	}
	allowed, err = mgr.Allow(ctx, "1.2.3.4")
	if err != nil || !allowed {
		t.Fatalf("expected 2nd request allowed, got allowed=%v err=%v", allowed, err)
	}
	allowed, err = mgr.Allow(ctx, "1.2.3.4")
	if err != nil || allowed {
		t.Fatalf("expected 3rd request rate limited, got allowed=%v err=%v", allowed, err)
	}

	// Clock skew backwards must not cause negative refill or break bucket
	now = now.Add(-5 * time.Second)
	allowed, err = mgr.Allow(ctx, "1.2.3.4")
	if err != nil || allowed {
		t.Fatalf("expected bucket still empty after backward clock skew, got allowed=%v err=%v", allowed, err)
	}

	// Advance clock by 2s -> refills 2 tokens (1s would be 1 token from 0; after -5s, last_refill moved to -5s,
	// so advance +6.1s from current `now` to reach 1.1s past original or reset cleanly)
	now = now.Add(6100 * time.Millisecond)
	allowed, err = mgr.Allow(ctx, "1.2.3.4")
	if err != nil || !allowed {
		t.Fatalf("expected refill to allow request, got allowed=%v err=%v", allowed, err)
	}

	mr.Close()
	if allowed, err := mgr.Allow(ctx, "1.2.3.4"); err == nil || allowed {
		t.Fatalf("expected error on closed redis, got allowed=%v err=%v", allowed, err)
	}
}
