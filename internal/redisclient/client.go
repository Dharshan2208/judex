package redisclient

import (
	"context"
	"fmt"
	"time"

	"github.com/Dharshan2208/judex/internal/config"
	"github.com/Dharshan2208/judex/internal/logutil"
	"github.com/redis/go-redis/v9"
)

func New(ctx context.Context, cfg config.RedisConfig) (*redis.Client, error) {
	client := redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if err := client.Ping(pingCtx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("connect to Redis %s: %w", cfg.Addr, err)
	}

	logutil.Info(ctx, "connected to Redis",
		"addr", cfg.Addr,
		"db", cfg.DB,
	)

	return client, nil
}
