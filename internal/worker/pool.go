package worker

import (
	"context"
	"time"

	"github.com/Dharshan2208/judex/internal/logutil"
)

type Pool struct {
	Workers []*Worker
}

func NewPool(count int, q JobQueue, s JobStore, stats JobStats, pm ContainerPool, jobTimeout ...time.Duration) *Pool {
	pool := &Pool{}
	logutil.Info(context.Background(), "creating worker pool",
		"count", count,
	)

	for i := 1; i <= count; i++ {
		pool.Workers = append(
			pool.Workers,
			NewWorker(i, q, s, stats, pm, jobTimeout...),
		)
	}

	return pool
}

func (p *Pool) Start() {
	for _, worker := range p.Workers {
		logutil.Info(context.Background(), "starting worker",
			"id", worker.ID,
		)
		go worker.Start()
	}
}
