package queue

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/redis/go-redis/v9"
)

const (
	statsKey       = "judex:stats"
	fieldSubmitted = "submitted"
	fieldCompleted = "completed"
	fieldFailed    = "failed"
)

type Stats struct {
	client *redis.Client
}

func NewStats(client *redis.Client) *Stats {
	return &Stats{client: client}
}

func (s *Stats) IncSubmitted(ctx context.Context) error {
	return s.inc(ctx, fieldSubmitted)
}

func (s *Stats) IncCompleted(ctx context.Context) error {
	return s.inc(ctx, fieldCompleted)
}

func (s *Stats) IncFailed(ctx context.Context) error {
	return s.inc(ctx, fieldFailed)
}

func (s *Stats) inc(ctx context.Context, field string) error {
	if s == nil || s.client == nil {
		return errors.New("stats redis client is nil")
	}
	if err := s.client.HIncrBy(ctx, statsKey, field, 1).Err(); err != nil {
		return fmt.Errorf("increment stat %s: %w", field, err)
	}
	return nil
}

func (s *Stats) Snapshot(ctx context.Context) (submitted uint64, completed uint64, failed uint64, err error) {
	if s == nil || s.client == nil {
		return 0, 0, 0, errors.New("stats redis client is nil")
	}
	vals, err := s.client.HGetAll(ctx, statsKey).Result()
	if err != nil {
		return 0, 0, 0, fmt.Errorf("read stats snapshot: %w", err)
	}

	if submitted, err = parseStatField(vals[fieldSubmitted], fieldSubmitted); err != nil {
		return 0, 0, 0, err
	}
	if completed, err = parseStatField(vals[fieldCompleted], fieldCompleted); err != nil {
		return 0, 0, 0, err
	}
	if failed, err = parseStatField(vals[fieldFailed], fieldFailed); err != nil {
		return 0, 0, 0, err
	}
	return submitted, completed, failed, nil
}

func parseStatField(raw, field string) (uint64, error) {
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse stat %s (%q): %w", field, raw, err)
	}
	return v, nil
}
