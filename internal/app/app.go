package app

import (
	"context"

	"github.com/Dharshan2208/judex/internal/logutil"
	"github.com/Dharshan2208/judex/internal/queue"
	redisclient "github.com/Dharshan2208/judex/internal/redis"
	"github.com/Dharshan2208/judex/internal/sandbox"
	"github.com/Dharshan2208/judex/internal/store"
	"github.com/Dharshan2208/judex/internal/worker"
	"github.com/redis/go-redis/v9"
)

type App struct {
	Redis       *redis.Client
	Queue       *queue.Queue
	Store       *store.RedisStore
	Pool        *worker.Pool
	PoolManager *sandbox.PoolManager

	Stats *queue.Stats
}

func New() *App {
	return NewWorker()
}

func NewAPI() *App {
	return newApp("api", 0)
}

func NewWorker() *App {
	return newApp("worker", 4)
}

func newApp(role string, workerCount int) *App {
	ctx := context.Background()
	logutil.Info(ctx, "application initializing", "role", role)

	redisClient := redisclient.New()
	q := queue.NewQueue(redisClient, 1000)
	s := store.NewRedisStore(redisClient)
	stats := queue.NewStats(redisClient)

	var p *worker.Pool
	var pm *sandbox.PoolManager
	if workerCount > 0 {

		languages := map[string]string{
			"go":     "judex-go",
			"python": "judex-python",
			"cpp":    "judex-cpp",
			"c":      "judex-c",
			"java":   "judex-java",
		}

		// initialising the poolmamager
		var err error
		pm, err = sandbox.NewPoolManager(workerCount, languages)
		if err != nil {
			logutil.Fatal(ctx, "failed to initialise the pool manager", "error", err)
		}

		p = worker.NewPool(workerCount, q, s, stats, pm)
	}

	logutil.Info(ctx, "application initialized",
		"role", role,
		"queue_size", 1000,
		"worker_count", workerCount,
	)

	return &App{
		Redis:       redisClient,
		Queue:       q,
		Store:       s,
		Pool:        p,
		PoolManager: pm,
		Stats:       stats,
	}
}
