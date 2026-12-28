package worker

import (
	"context"
	"sync"
	"time"

	"github.com/Dharshan2208/judex/internal/logutil"
)

type Pool struct {
	Workers []*Worker
	wg      sync.WaitGroup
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

func (p *Pool) Start(ctx context.Context) {
	for _, w := range p.Workers {
		logutil.Info(ctx, "starting worker",
			"id", w.ID,
		)
		p.wg.Add(1)
		go func(worker *Worker) {
			defer p.wg.Done()
			worker.Start(ctx)
		}(w)
	}
}

func (p *Pool) Wait() {
	p.wg.Wait()
}
