package limiter

import (
	"context"
	"time"

	"github.com/Dharshan2208/judex/internal/logutil"
	"github.com/redis/go-redis/v9"
)

const defaultLimiterTTLSeconds = 1800

type RedisManager struct {
	client *redis.Client

	capacity   float64
	refillRate float64
	ttlSeconds int
	now        func() time.Time
}

func NewRedisManager(client *redis.Client, capacity float64, refillRate float64, ttl ...time.Duration) *RedisManager {
	ttlSeconds := defaultLimiterTTLSeconds
	if len(ttl) > 0 && ttl[0] > 0 {
		ttlSeconds = max(1, int(ttl[0].Seconds()))
	}
	return &RedisManager{
		client:     client,
		capacity:   capacity,
		refillRate: refillRate,
		ttlSeconds: ttlSeconds,
		now:        time.Now,
	}
}

func (m *RedisManager) Allow(ctx context.Context, key string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()

	nowFn := m.now
	if nowFn == nil {
		nowFn = time.Now
	}
	ttl := m.ttlSeconds
	if ttl <= 0 {
		ttl = defaultLimiterTTLSeconds
	}

	redisKey := "ratelimit:" + key

	result, err := allowScript.Run(
		ctx,
		m.client,
		[]string{redisKey},
		m.capacity,
		m.refillRate,
		nowFn().UnixMilli(),
		ttl,
	).Int()
	if err != nil {
		logutil.Error(ctx, "rate limiter script failed",
			"key", redisKey,
			"error", err,
		)
		return false, err
	}

	return result == 1, nil
}
